package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 白名单管理：启动参数是最低基线，后台增删的条目落到 allowlist.json。
//
// 每次变更都重建一个 proxyPolicy 并原子替换，新请求立刻生效；已经建立的会话
// 不受影响，只是下一次 checkTarget 用新规则。

type allowlistEntry struct {
	Value   string `json:"value"`
	AddedAt string `json:"addedAt"`
	AddedBy string `json:"addedBy"`
}

type allowlistStore struct {
	mu      sync.Mutex
	path    string
	base    []string
	origins string
	ports   string
	extra   []allowlistEntry
}

func newAllowlistStore(path string, base []string, origins, ports string) *allowlistStore {
	return &allowlistStore{
		path:    path,
		base:    append([]string(nil), base...),
		origins: origins,
		ports:   ports,
	}
}

func (a *allowlistStore) load() error {
	if a.path == "" {
		return nil
	}
	payload, err := os.ReadFile(a.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var entries []allowlistEntry
	if err := json.Unmarshal(payload, &entries); err != nil {
		return fmt.Errorf("白名单文件解析失败: %w", err)
	}
	a.mu.Lock()
	a.extra = entries
	a.mu.Unlock()
	return nil
}

func (a *allowlistStore) saveLocked() error {
	if a.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(a.extra, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(a.path, payload, 0o600)
}

// build 用「启动参数 + 后台条目」重建策略。
func (a *allowlistStore) build() (*proxyPolicy, error) {
	a.mu.Lock()
	values := append([]string(nil), a.base...)
	for _, entry := range a.extra {
		values = append(values, entry.Value)
	}
	a.mu.Unlock()
	return newProxyPolicyWithPorts(strings.Join(values, ","), a.origins, a.ports)
}

// validateAllowlistValue 只接受域名、后缀和 CIDR，拒绝能变成开放代理的写法。
func validateAllowlistValue(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("不能为空")
	}
	if len(value) > 255 {
		return errors.New("条目过长")
	}
	if value == "*" || value == "0.0.0.0/0" || value == "::/0" {
		return errors.New("不允许放通全部目标")
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return errors.New("不能包含空白字符")
	}
	return nil
}

func (a *allowlistStore) add(value, user string) error {
	value = strings.TrimSpace(value)
	if err := validateAllowlistValue(value); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, entry := range a.extra {
		if strings.EqualFold(entry.Value, value) {
			return errors.New("该条目已存在")
		}
	}
	// 先在副本上验证能解析，避免把坏条目写进文件。
	candidate := append(append([]string(nil), a.base...), value)
	for _, entry := range a.extra {
		candidate = append(candidate, entry.Value)
	}
	if _, err := newProxyPolicyWithPorts(strings.Join(candidate, ","), a.origins, a.ports); err != nil {
		return fmt.Errorf("条目无法解析: %w", err)
	}

	a.extra = append(a.extra, allowlistEntry{
		Value:   value,
		AddedAt: time.Now().Format("2006-01-02 15:04:05"),
		AddedBy: user,
	})
	return a.saveLocked()
}

func (a *allowlistStore) remove(value string) error {
	value = strings.TrimSpace(value)
	a.mu.Lock()
	defer a.mu.Unlock()
	for index, entry := range a.extra {
		if strings.EqualFold(entry.Value, value) {
			a.extra = append(a.extra[:index], a.extra[index+1:]...)
			return a.saveLocked()
		}
	}
	return errors.New("要删除的条目不存在（启动参数里的条目不能在这里删）")
}

type allowlistSnapshot struct {
	Base      []string         `json:"base"`
	Extra     []allowlistEntry `json:"extra"`
	Effective int              `json:"effective"`
	Audit     []auditEntry     `json:"audit"`
}

func (a *allowlistStore) snapshot(policy *proxyPolicy) allowlistSnapshot {
	a.mu.Lock()
	extra := append([]allowlistEntry(nil), a.extra...)
	base := append([]string(nil), a.base...)
	a.mu.Unlock()

	sort.Slice(extra, func(i, j int) bool { return extra[i].Value < extra[j].Value })
	return allowlistSnapshot{
		Base:      base,
		Extra:     extra,
		Effective: len(policy.allowedTargets) + len(policy.allowedSuffixes) + len(policy.allowedCIDRs),
		Audit:     auditSnapshot(),
	}
}

// ---------------------------------------------------------------------------
// 审计
// ---------------------------------------------------------------------------

type auditEntry struct {
	At     string `json:"at"`
	Action string `json:"action"`
	User   string `json:"user,omitempty"`
	Detail string `json:"detail,omitempty"`
}

var auditTrail struct {
	mu    sync.Mutex
	items []auditEntry
}

const auditCapacity = 200

func writeAuditTrail(action, user, detail string) {
	auditTrail.mu.Lock()
	defer auditTrail.mu.Unlock()
	auditTrail.items = append(auditTrail.items, auditEntry{
		At:     time.Now().Format("01-02 15:04:05"),
		Action: action,
		User:   user,
		Detail: detail,
	})
	if len(auditTrail.items) > auditCapacity {
		auditTrail.items = auditTrail.items[len(auditTrail.items)-auditCapacity:]
	}
}

func auditSnapshot() []auditEntry {
	auditTrail.mu.Lock()
	defer auditTrail.mu.Unlock()
	items := make([]auditEntry, len(auditTrail.items))
	copy(items, auditTrail.items)
	for left, right := 0, len(items)-1; left < right; left, right = left+1, right-1 {
		items[left], items[right] = items[right], items[left]
	}
	return items
}

// ---------------------------------------------------------------------------
// HTTP
// ---------------------------------------------------------------------------

func (s *proxyServer) handleAdminAllowlist(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if s.allowlist == nil {
		writeJSON(w, http.StatusOK, allowlistSnapshot{})
		return
	}

	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.allowlist.snapshot(s.currentPolicy()))
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var request struct {
		Action string `json:"action"`
		Value  string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}

	var err error
	switch request.Action {
	case "add":
		err = s.allowlist.add(request.Value, s.adminUser)
	case "remove":
		err = s.allowlist.remove(request.Value)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action 只能是 add 或 remove"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	policy, err := s.allowlist.build()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "重建白名单失败: " + err.Error()})
		return
	}
	s.policyPtr.Store(policy)

	writeAuditTrail("allowlist_"+request.Action, s.adminUser, request.Value)
	writeJSON(w, http.StatusOK, s.allowlist.snapshot(policy))
}
