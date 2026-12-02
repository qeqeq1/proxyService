package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 冻结页归档：上游返回「冻结/拦截 + IP」的页面时，把原文留在本地，
// 后台可以按时间查「谁、什么时候、哪个出口、访问什么地址时被冻的」。
//
// 原文里可能包含学号或姓名，属于敏感数据，所以只落在本机 data/freezes 目录，
// 权限 0700/0600，不随日志输出，也不进任何上报。
const (
	freezeKeepCount   = 100
	freezeKeepAge     = 30 * 24 * time.Hour
	freezeMaxBodySize = 256 * 1024
)

type freezeCase struct {
	ID        string `json:"id"`
	At        string `json:"at"`
	SessionID string `json:"sessionId,omitempty"`
	Account   string `json:"account,omitempty"`
	Host      string `json:"host"`
	Path      string `json:"path"`
	NodeID    string `json:"nodeId,omitempty"`
	RemoteIP  string `json:"remoteIp,omitempty"`
	Status    int    `json:"status"`
	Size      int    `json:"size"`
	File      string `json:"file"`
}

type freezeArchive struct {
	mu    sync.Mutex
	dir   string
	items []freezeCase
}

func newFreezeArchive(dir string) *freezeArchive {
	return &freezeArchive{dir: dir}
}

func (a *freezeArchive) load() error {
	if a.dir == "" {
		return nil
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	items := make([]freezeCase, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		payload, err := os.ReadFile(filepath.Join(a.dir, entry.Name()))
		if err != nil {
			continue
		}
		var item freezeCase
		if err := json.Unmarshal(payload, &item); err != nil {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].At > items[j].At })

	a.mu.Lock()
	a.items = items
	a.mu.Unlock()
	return a.prune()
}

// Save 写入一条冻结记录；body 超过上限时截断，仍保留头部可供判断。
func (a *freezeArchive) Save(item freezeCase, body []byte) {
	if a.dir == "" {
		return
	}
	if len(body) > freezeMaxBodySize {
		body = body[:freezeMaxBodySize]
	}

	now := time.Now()
	item.At = now.Format("2006-01-02 15:04:05")
	item.Size = len(body)
	item.ID = now.Format("20060102-150405") + "-" + randomID()
	item.File = item.ID + ".html"

	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(a.dir, item.File), body, 0o600); err != nil {
		return
	}
	payload, err := json.Marshal(item)
	if err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(a.dir, item.ID+".json"), payload, 0o600); err != nil {
		return
	}

	a.mu.Lock()
	a.items = append([]freezeCase{item}, a.items...)
	a.mu.Unlock()
	_ = a.prune()
}

// prune 按数量与时间清理，避免磁盘无限增长。
func (a *freezeArchive) prune() error {
	a.mu.Lock()
	items := a.items
	a.items = nil
	a.mu.Unlock()

	cutoff, _ := time.Parse("2006-01-02 15:04:05", time.Now().Add(-freezeKeepAge).Format("2006-01-02 15:04:05"))
	kept := make([]freezeCase, 0, len(items))
	for _, item := range items {
		if len(kept) >= freezeKeepCount {
			break
		}
		if item.At != "" {
			if at, err := time.Parse("2006-01-02 15:04:05", item.At); err == nil && at.Before(cutoff) {
				break
			}
		}
		kept = append(kept, item)
	}

	keepFiles := make(map[string]bool, len(kept)*2)
	for _, item := range kept {
		keepFiles[item.ID+".json"] = true
		keepFiles[item.File] = true
	}

	if a.dir != "" {
		entries, err := os.ReadDir(a.dir)
		if err == nil {
			for _, entry := range entries {
				if entry.IsDir() || keepFiles[entry.Name()] {
					continue
				}
				_ = os.Remove(filepath.Join(a.dir, entry.Name()))
			}
		}
	}

	a.mu.Lock()
	a.items = kept
	a.mu.Unlock()
	return nil
}

// recentStats 统计最近一小时的冻结次数，以及最后一条的时间与出口。
func (a *freezeArchive) recentStats(now time.Time) (count int, last string, lastNode string) {
	if a == nil {
		return 0, "", ""
	}
	items := a.List()
	if len(items) == 0 {
		return 0, "", ""
	}
	deadline := now.Add(-time.Hour)
	for _, item := range items {
		at, err := time.ParseInLocation("2006-01-02 15:04:05", item.At, time.Local)
		if err != nil {
			continue
		}
		if at.After(deadline) {
			count++
		}
	}
	latest := items[0]
	last = latest.At
	lastNode = latest.NodeID
	return count, last, lastNode
}

// Clear 删除全部归档原文与索引。后台手动清理时调用。
func (a *freezeArchive) Clear() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	entries, err := os.ReadDir(a.dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(a.dir, entry.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	a.items = nil
	return nil
}

func (a *freezeArchive) List() []freezeCase {
	a.mu.Lock()
	defer a.mu.Unlock()
	items := make([]freezeCase, len(a.items))
	copy(items, a.items)
	return items
}

func (a *freezeArchive) Body(id string) ([]byte, bool) {
	if id == "" || strings.ContainsAny(id, "/\\.") {
		return nil, false
	}
	a.mu.Lock()
	var file string
	for _, item := range a.items {
		if item.ID == id {
			file = item.File
			break
		}
	}
	a.mu.Unlock()
	if file == "" || strings.ContainsAny(file, "/\\") || strings.Contains(file, "..") {
		return nil, false
	}
	payload, err := os.ReadFile(filepath.Join(a.dir, file))
	if err != nil {
		return nil, false
	}
	return payload, true
}

// recordFreeze 在命中冻结页时调用，把原文与上下文一起归档。
func (s *proxyServer) recordFreeze(session *proxySession, targetURL string, nodeID string, status int, body []byte) {
	if s.freezes == nil {
		return
	}
	item := freezeCase{
		Host:   hostOf(targetURL),
		Path:   pathOf(targetURL),
		NodeID: nodeID,
		Status: status,
	}
	if session != nil {
		item.SessionID = shortSessionID(session.id)
		if ip, _, account := session.meta(); true {
			item.RemoteIP = ip
			item.Account = account
		}
	}
	s.freezes.Save(item, body)
}

// handleAdminFreezes 返回冻结记录列表；POST 表示清空全部记录。
func (s *proxyServer) handleAdminFreezes(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.Method == http.MethodPost {
		if s.freezes == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "冻结归档未启用"})
			return
		}
		if err := s.freezes.Clear(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeAuditTrail("freeze_clear", s.adminUser, "清空冻结记录")
		writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
		return
	}

	items := []freezeCase{}
	if s.freezes != nil {
		items = s.freezes.List()
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleAdminFreezeBody 返回某条冻结记录的页面原文，按 HTML 直接展示。
func (s *proxyServer) handleAdminFreezeBody(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id := r.URL.Query().Get("id")
	body, ok := s.freezes.Body(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}

func hostOf(raw string) string {
	if parsed, err := parseURL(raw); err == nil {
		return parsed
	}
	return ""
}

func pathOf(raw string) string {
	if index := strings.Index(raw, "://"); index >= 0 {
		rest := raw[index+3:]
		if slash := strings.Index(rest, "/"); slash >= 0 {
			path := rest[slash:]
			if question := strings.Index(path, "?"); question >= 0 {
				path = path[:question]
			}
			return path
		}
	}
	return "/"
}

func shortSessionID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

func parseURL(raw string) (string, error) {
	index := strings.Index(raw, "://")
	if index < 0 {
		return "", fmt.Errorf("no scheme")
	}
	rest := raw[index+3:]
	if slash := strings.Index(rest, "/"); slash >= 0 {
		rest = rest[:slash]
	}
	return rest, nil
}
