package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// 配置库：白名单、节点目录、运行设置、审计都放在一个 SQLite 里。
//
// 为什么不再用 env + JSON：
//   - 同样是"后台可改"的东西，一半在 env（改了要重启）、一半在文件（并发写会互相覆盖）；
//   - 备份时要拷三个文件，容易漏；
//   - JSON 只能整文件重写，改一条要冒丢数据的风险。
//
// 凭据库是另一个文件（config.db 明文、proxy-sessions.db 加密），互不影响。
type configStore struct {
	db   *sql.DB
	path string
}

const configSchema = `
CREATE TABLE IF NOT EXISTS settings (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS allowlist (
	value      TEXT PRIMARY KEY,
	added_by   TEXT,
	added_at   TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS nodes (
	id         TEXT PRIMARY KEY,
	name       TEXT,
	token_hash TEXT NOT NULL,
	pool       TEXT,
	enabled    INTEGER NOT NULL DEFAULT 1,
	rate_limit INTEGER NOT NULL DEFAULT 0,
	note       TEXT,
	created_at TEXT NOT NULL,
	updated_at TEXT
);
CREATE TABLE IF NOT EXISTS audit (
	id     INTEGER PRIMARY KEY AUTOINCREMENT,
	at     TEXT NOT NULL,
	action TEXT NOT NULL,
	user   TEXT,
	detail TEXT
);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit(at);
CREATE TABLE IF NOT EXISTS request_log (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	at      TEXT NOT NULL,
	account TEXT,
	host    TEXT NOT NULL,
	path    TEXT NOT NULL,
	node    TEXT,
	status  INTEGER NOT NULL DEFAULT 0,
	message INTEGER NOT NULL DEFAULT 0,
	outcome TEXT,
	error   TEXT
);
CREATE INDEX IF NOT EXISTS idx_request_log_at ON request_log(at);
CREATE INDEX IF NOT EXISTS idx_request_log_account ON request_log(account);
`

func openConfigStore(path string) (*configStore, error) {
	if path == "" {
		return nil, fmt.Errorf("配置库路径为空")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(configSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("初始化配置库失败: %w", err)
	}
	return &configStore{db: db, path: path}, nil
}

func (c *configStore) close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return c.db.Close()
}

// ---------------------------------------------------------------------------
// settings
// ---------------------------------------------------------------------------

func (c *configStore) setting(key, fallback string) string {
	if c == nil {
		return fallback
	}
	var value string
	err := c.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if err != nil || value == "" {
		return fallback
	}
	return value
}

func (c *configStore) setSetting(key, value string) error {
	if c == nil {
		return fmt.Errorf("配置库未初始化")
	}
	_, err := c.db.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().Format("2006-01-02 15:04:05"),
	)
	return err
}

// settingBool 把 "1" / "true" / "on" 视为真，其余一律假。
func (c *configStore) settingBool(key string, fallback bool) bool {
	raw := strings.ToLower(strings.TrimSpace(c.setting(key, "")))
	if raw == "" {
		return fallback
	}
	switch raw {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

func (c *configStore) settingInt(key string, fallback int) int {
	raw := c.setting(key, "")
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return parsed
}

// ---------------------------------------------------------------------------
// allowlist
// ---------------------------------------------------------------------------

type allowlistRow struct {
	Value   string `json:"value"`
	AddedBy string `json:"addedBy,omitempty"`
	AddedAt string `json:"addedAt"`
}

func (c *configStore) allowlistRows() []allowlistRow {
	if c == nil {
		return nil
	}
	rows, err := c.db.Query(`SELECT value, COALESCE(added_by,''), added_at FROM allowlist ORDER BY value`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var items []allowlistRow
	for rows.Next() {
		var item allowlistRow
		if err := rows.Scan(&item.Value, &item.AddedBy, &item.AddedAt); err != nil {
			continue
		}
		items = append(items, item)
	}
	return items
}

func (c *configStore) allowlistAdd(value, user string) error {
	if c == nil {
		return fmt.Errorf("配置库未初始化")
	}
	_, err := c.db.Exec(
		`INSERT INTO allowlist (value, added_by, added_at) VALUES (?, ?, ?)`,
		value, user, time.Now().Format("2006-01-02 15:04:05"),
	)
	if err != nil && isUniqueViolation(err) {
		return fmt.Errorf("该条目已存在")
	}
	return err
}

func (c *configStore) allowlistRemove(value string) (bool, error) {
	if c == nil {
		return false, fmt.Errorf("配置库未初始化")
	}
	result, err := c.db.Exec(`DELETE FROM allowlist WHERE value = ?`, value)
	if err != nil {
		return false, err
	}
	affected, _ := result.RowsAffected()
	return affected > 0, nil
}

// ---------------------------------------------------------------------------
// nodes
// ---------------------------------------------------------------------------

func (c *configStore) nodeRows() []nodeRecord {
	if c == nil {
		return nil
	}
	rows, err := c.db.Query(
		`SELECT id, COALESCE(name,''), token_hash, COALESCE(pool,''), enabled, rate_limit,
		        COALESCE(note,''), created_at, COALESCE(updated_at,'')
		   FROM nodes ORDER BY id`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var items []nodeRecord
	for rows.Next() {
		var record nodeRecord
		var enabled int
		if err := rows.Scan(&record.ID, &record.Name, &record.TokenHash, &record.Pool, &enabled,
			&record.RateLimit, &record.Note, &record.CreatedAt, &record.UpdatedAt); err != nil {
			continue
		}
		record.Enabled = enabled == 1
		items = append(items, record)
	}
	return items
}

func (c *configStore) nodeGet(id string) *nodeRecord {
	if c == nil {
		return nil
	}
	var record nodeRecord
	var enabled int
	err := c.db.QueryRow(
		`SELECT id, COALESCE(name,''), token_hash, COALESCE(pool,''), enabled, rate_limit,
		        COALESCE(note,''), created_at, COALESCE(updated_at,'')
		   FROM nodes WHERE id = ?`, id,
	).Scan(&record.ID, &record.Name, &record.TokenHash, &record.Pool, &enabled,
		&record.RateLimit, &record.Note, &record.CreatedAt, &record.UpdatedAt)
	if err != nil {
		return nil
	}
	record.Enabled = enabled == 1
	return &record
}

func (c *configStore) nodeUpsert(record nodeRecord) error {
	if c == nil {
		return fmt.Errorf("配置库未初始化")
	}
	enabled := 0
	if record.Enabled {
		enabled = 1
	}
	_, err := c.db.Exec(
		`INSERT INTO nodes (id, name, token_hash, pool, enabled, rate_limit, note, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   name = excluded.name, token_hash = excluded.token_hash, pool = excluded.pool,
		   enabled = excluded.enabled, rate_limit = excluded.rate_limit,
		   note = excluded.note, updated_at = excluded.updated_at`,
		record.ID, record.Name, record.TokenHash, record.Pool, enabled, record.RateLimit,
		record.Note, record.CreatedAt, record.UpdatedAt,
	)
	return err
}

func (c *configStore) nodeDelete(id string) (bool, error) {
	if c == nil {
		return false, fmt.Errorf("配置库未初始化")
	}
	result, err := c.db.Exec(`DELETE FROM nodes WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	affected, _ := result.RowsAffected()
	return affected > 0, nil
}

// ---------------------------------------------------------------------------
// audit
// ---------------------------------------------------------------------------

func (c *configStore) auditAppend(action, user, detail string) {
	if c == nil {
		return
	}
	_, _ = c.db.Exec(
		`INSERT INTO audit (at, action, user, detail) VALUES (?, ?, ?, ?)`,
		time.Now().Format("01-02 15:04:05"), action, user, detail,
	)
	// 只保留最近 500 条，避免表无限增长。
	_, _ = c.db.Exec(`DELETE FROM audit WHERE id NOT IN (SELECT id FROM audit ORDER BY id DESC LIMIT 500)`)
}

func (c *configStore) auditList(limit int) []auditEntry {
	if c == nil {
		return nil
	}
	if limit <= 0 {
		limit = 200
	}
	rows, err := c.db.Query(
		`SELECT at, action, COALESCE(user,''), COALESCE(detail,'')
		   FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var items []auditEntry
	for rows.Next() {
		var item auditEntry
		if err := rows.Scan(&item.At, &item.Action, &item.User, &item.Detail); err != nil {
			continue
		}
		items = append(items, item)
	}
	return items
}

func isUniqueViolation(err error) bool {
	return err != nil && (containsAny(err.Error(), "UNIQUE constraint", "constraint failed"))
}

func containsAny(text string, parts ...string) bool {
	for _, part := range parts {
		if len(part) > 0 && len(text) >= len(part) {
			for i := 0; i+len(part) <= len(text); i++ {
				if text[i:i+len(part)] == part {
					return true
				}
			}
		}
	}
	return false
}
