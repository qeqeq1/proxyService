package main

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// 后台图表的数据来源。
//
// 时间序列（请求趋势、延时分位趋势）来自 metrics 的三层内存桶，重启即清零；
// 分类统计（出口节点、状态码、异常原因、账号、目标）来自 request_log 落盘表，
// 按所选档位回查。两边都不做「全量扫描」：分类统计只扫档位范围内的行，
// 结果按档位缓存 10 秒，避免每 5 秒轮询都重扫一遍 7 天的日志。
const insightCacheTTL = 10 * time.Second

type insightRow struct {
	Key    string `json:"key"`
	Label  string `json:"label,omitempty"`
	Count  int64  `json:"count"`
	Errors int64  `json:"errors"`
	AvgMs  int64  `json:"avgMs"`
	MaxMs  int64  `json:"maxMs"`
}

type insightsSnapshot struct {
	Range    string       `json:"range"`
	Since    string       `json:"since"`
	Total    int64        `json:"total"`
	Nodes    []insightRow `json:"nodes"`
	Statuses []insightRow `json:"statuses"`
	Outcomes []insightRow `json:"outcomes"`
	Accounts []insightRow `json:"accounts"`
	Hosts    []insightRow `json:"hosts"`
}

var (
	insightMu     sync.Mutex
	insightAt     time.Time
	insightKey    string
	insightCached insightsSnapshot
)

// 状态码分档。与 request_log 的筛选分支保持同一套口径：0 表示没拿到响应。
const insightStatusExpr = `CASE
		WHEN status = 0 THEN 'none'
		WHEN status < 200 THEN 'other'
		WHEN status < 300 THEN '2xx'
		WHEN status < 400 THEN '3xx'
		WHEN status < 500 THEN '4xx'
		ELSE '5xx' END`

func (s *proxyServer) handleAdminInsights(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	rangeKey := resolveMetricRange(r.URL.Query().Get("range")).Key

	insightMu.Lock()
	if insightKey == rangeKey && time.Since(insightAt) < insightCacheTTL {
		cached := insightCached
		insightMu.Unlock()
		writeJSON(w, http.StatusOK, cached)
		return
	}
	insightMu.Unlock()

	snapshot := s.buildInsights(rangeKey)

	insightMu.Lock()
	insightKey, insightAt, insightCached = rangeKey, time.Now(), snapshot
	insightMu.Unlock()

	writeJSON(w, http.StatusOK, snapshot)
}

func (s *proxyServer) buildInsights(rangeKey string) insightsSnapshot {
	window := resolveMetricRange(rangeKey)
	span := window.Size * time.Duration(window.Points)
	since := time.Now().Add(-span).Format("2006-01-02 15:04:05")

	snapshot := insightsSnapshot{
		Range:    window.Key,
		Since:    since,
		Nodes:    []insightRow{},
		Statuses: []insightRow{},
		Outcomes: []insightRow{},
		Accounts: []insightRow{},
		Hosts:    []insightRow{},
	}
	if s.config == nil {
		return snapshot
	}

	snapshot.Nodes = s.aggregateLogs("COALESCE(NULLIF(node, ''), 'local')", "", since, 0)
	for index := range snapshot.Nodes {
		if snapshot.Nodes[index].Key == "local" {
			snapshot.Nodes[index].Label = "本机直连"
		} else {
			snapshot.Nodes[index].Label = snapshot.Nodes[index].Key
		}
		snapshot.Total += snapshot.Nodes[index].Count
	}

	statusLabels := map[string]string{
		"none":  "无响应",
		"other": "其他",
		"2xx":   "2xx 成功",
		"3xx":   "3xx 跳转",
		"4xx":   "4xx 客户端",
		"5xx":   "5xx 上游",
	}
	snapshot.Statuses = s.aggregateLogs(insightStatusExpr, "", since, 0)
	for index := range snapshot.Statuses {
		snapshot.Statuses[index].Label = statusLabels[snapshot.Statuses[index].Key]
		if snapshot.Statuses[index].Label == "" {
			snapshot.Statuses[index].Label = snapshot.Statuses[index].Key
		}
	}

	// 异常原因只列非 ok 的，正常请求占绝大多数，混进来会把其他分类压成一条线。
	snapshot.Outcomes = s.aggregateLogs(
		"COALESCE(NULLIF(outcome, ''), 'unknown')",
		"outcome IS NOT NULL AND outcome <> '' AND outcome <> 'ok'",
		since, 0)
	snapshot.Accounts = s.aggregateLogs("account", "account <> ''", since, 12)
	snapshot.Hosts = s.aggregateLogs("host", "host <> ''", since, 12)
	return snapshot
}

// aggregateLogs 按一个维度聚合请求日志。
//
// expression 与 extraWhere 只接受本文件里写死的 SQL 片段，不接受任何外部输入；
// 调用方要给 limit 时也只传常量。since 走参数绑定。
func (s *proxyServer) aggregateLogs(expression, extraWhere, since string, limit int) []insightRow {
	rows := []insightRow{}

	query := `SELECT ` + expression + ` AS k,
		COUNT(*) AS n,
		SUM(CASE WHEN outcome IS NOT NULL AND outcome <> '' AND outcome <> 'ok' THEN 1 ELSE 0 END) AS err,
		CAST(AVG(message) AS INTEGER) AS avg_ms,
		MAX(message) AS max_ms
		FROM request_log WHERE at >= ?`
	if extraWhere != "" {
		query += " AND " + extraWhere
	}
	query += " GROUP BY k ORDER BY n DESC"
	if limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", limit)
	}

	result, err := s.config.db.Query(query, since)
	if err != nil {
		return rows
	}
	defer result.Close()

	for result.Next() {
		var row insightRow
		if err := result.Scan(&row.Key, &row.Count, &row.Errors, &row.AvgMs, &row.MaxMs); err != nil {
			continue
		}
		rows = append(rows, row)
	}
	return rows
}
