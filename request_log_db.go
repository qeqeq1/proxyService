package main

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 请求日志落盘。
//
// 内存里只留最近 200 条供页面实时看，历史查询走这里。写入走批量，
// 不阻塞请求：通道满了直接丢，日志不值得让用户等。
const (
	requestLogKeepDays  = 7
	requestLogMaxRows   = 300000
	requestLogBatch     = 200
	requestLogQueueSize = 1024
)

// requestLogEntry 带上完整时间：记录里只有时分秒，跨零点时补日期会错一天。
type requestLogEntry struct {
	At     time.Time
	Record requestRecord
}

type requestLogWriter struct {
	config *configStore
	ch     chan requestLogEntry
	done   chan struct{}
	once   sync.Once
}

func newRequestLogWriter(config *configStore) *requestLogWriter {
	if config == nil {
		return nil
	}
	writer := &requestLogWriter{
		config: config,
		ch:     make(chan requestLogEntry, requestLogQueueSize),
		done:   make(chan struct{}),
	}
	go writer.loop()
	return writer
}

// enqueue 永不阻塞：队列满说明写入跟不上，丢掉这一条好过拖慢请求。
func (w *requestLogWriter) enqueue(record requestRecord) {
	if w == nil {
		return
	}
	select {
	case w.ch <- requestLogEntry{At: time.Now(), Record: record}:
	default:
	}
}

func (w *requestLogWriter) loop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	batch := make([]requestLogEntry, 0, requestLogBatch)
	lastPrune := time.Now()

	flush := func() {
		if len(batch) == 0 {
			return
		}
		w.insert(batch)
		batch = batch[:0]
	}

	for {
		select {
		case entry := <-w.ch:
			batch = append(batch, entry)
			if len(batch) >= requestLogBatch {
				flush()
			}
		case <-ticker.C:
			flush()
			if time.Since(lastPrune) > time.Hour {
				w.prune()
				lastPrune = time.Now()
			}
		case <-w.done:
			flush()
			return
		}
	}
}

func (w *requestLogWriter) insert(batch []requestLogEntry) {
	tx, err := w.config.db.Begin()
	if err != nil {
		return
	}
	statement, err := tx.Prepare(`INSERT INTO request_log (at, account, host, path, node, status, message, outcome, error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		tx.Rollback()
		return
	}
	defer statement.Close()

	for _, entry := range batch {
		record := entry.Record
		at := entry.At.Format("2006-01-02 15:04:05")
		if _, err := statement.Exec(at, record.Account, record.Host, record.Path, record.Node, record.Status, record.Millis, record.Outcome, record.Error); err != nil {
			tx.Rollback()
			return
		}
	}
	_ = tx.Commit()
}

func (w *requestLogWriter) prune() {
	cutoff := time.Now().AddDate(0, 0, -requestLogKeepDays).Format("2006-01-02 15:04:05")
	_, _ = w.config.db.Exec(`DELETE FROM request_log WHERE at < ?`, cutoff)

	var count int
	if err := w.config.db.QueryRow(`SELECT COUNT(*) FROM request_log`).Scan(&count); err != nil {
		return
	}
	if count > requestLogMaxRows {
		excess := count - requestLogMaxRows
		_, _ = w.config.db.Exec(`DELETE FROM request_log WHERE id IN (SELECT id FROM request_log ORDER BY id ASC LIMIT ?)`, excess)
	}
}

func (w *requestLogWriter) close() {
	if w == nil {
		return
	}
	w.once.Do(func() { close(w.done) })
}

// queryRequestLog 按条件查历史日志，新的在前。
func (s *proxyServer) queryRequestLog(filter requestLogFilter) []requestRecord {
	rows := []requestRecord{}
	if s.config == nil {
		return rows
	}

	where := []string{"1=1"}
	args := []any{}
	if filter.Keyword != "" {
		like := "%" + filter.Keyword + "%"
		where = append(where, "(account LIKE ? OR host LIKE ? OR path LIKE ? OR error LIKE ?)")
		args = append(args, like, like, like, like)
	}
	if filter.Node != "" {
		if filter.Node == "本机" {
			where = append(where, "(node IS NULL OR node = '')")
		} else {
			where = append(where, "node = ?")
			args = append(args, filter.Node)
		}
	}
	switch filter.Status {
	case "2xx":
		where = append(where, "status >= 200 AND status < 300")
	case "3xx":
		where = append(where, "status >= 300 AND status < 400")
	case "4xx":
		where = append(where, "status >= 400 AND status < 500")
	case "5xx":
		where = append(where, "status >= 500")
	case "none":
		where = append(where, "status = 0")
	}

	limit := filter.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}

	query := `SELECT at, account, host, path, node, status, message, outcome, error
	          FROM request_log WHERE ` + strings.Join(where, " AND ") + ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	result, err := s.config.db.Query(query, args...)
	if err != nil {
		return rows
	}
	defer result.Close()

	for result.Next() {
		var (
			at      string
			account string
			host    string
			path    string
			node    string
			status  int
			millis  int64
			outcome string
			errText string
		)
		if err := result.Scan(&at, &account, &host, &path, &node, &status, &millis, &outcome, &errText); err != nil {
			continue
		}
		rows = append(rows, requestRecord{
			At:      at[11:],
			Account: account,
			Host:    host,
			Path:    path,
			Node:    node,
			Status:  status,
			Millis:  millis,
			Outcome: outcome,
			Error:   errText,
		})
	}
	return rows
}

type requestLogFilter struct {
	Keyword string
	Node    string
	Status  string
	Limit   int
}

// handleAdminRequestSearch 查询历史请求日志。
func (s *proxyServer) handleAdminRequestSearch(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	filter := requestLogFilter{
		Keyword: strings.TrimSpace(r.URL.Query().Get("q")),
		Node:    strings.TrimSpace(r.URL.Query().Get("node")),
		Status:  strings.TrimSpace(r.URL.Query().Get("status")),
		Limit:   limit,
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": s.queryRequestLog(filter)})
}
