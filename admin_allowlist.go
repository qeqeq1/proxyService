package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// 白名单：启动参数是最低基线，后台增删的条目存在配置库的 allowlist 表。
//
// 每次变更都重建一个 proxyPolicy 并原子替换，新请求立刻生效；已经建立的会话
// 不受影响，只是下一次 checkTarget 用新规则。

type allowlistEntry struct {
	Value   string `json:"value"`
	AddedAt string `json:"addedAt"`
	AddedBy string `json:"addedBy"`
}

type allowlistStore struct {
	base    []string
	origins string
	ports   string
	extra   []allowlistEntry
	config  *configStore

	mu sync.Mutex
}

func newAllowlistStore(config *configStore, base []string, origins, ports string) *allowlistStore {
	store := &allowlistStore{
		base:    append([]string(nil), base...),
		origins: origins,
		ports:   ports,
		config:  config,
	}
	store.reload()
	return store
}

// reload 从配置库同步到内存；后台每次改动后调用。
func (a *allowlistStore) reload() {
	if a.config == nil {
		return
	}
	rows := a.config.allowlistRows()
	items := make([]allowlistEntry, 0, len(rows))
	for _, row := range rows {
		items = append(items, allowlistEntry{Value: row.Value, AddedAt: row.AddedAt, AddedBy: row.AddedBy})
	}
	a.mu.Lock()
	a.extra = items
	a.mu.Unlock()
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
	if a.config == nil {
		return errors.New("配置库未初始化")
	}

	// 先在副本上验证能解析，避免把坏条目写进库。
	candidate := append([]string(nil), a.base...)
	a.mu.Lock()
	for _, entry := range a.extra {
		candidate = append(candidate, entry.Value)
	}
	extraCount := len(a.extra)
	a.mu.Unlock()
	candidate = append(candidate, value)
	_ = extraCount

	if _, err := newProxyPolicyWithPorts(strings.Join(candidate, ","), a.origins, a.ports); err != nil {
		return fmt.Errorf("条目无法解析: %w", err)
	}

	if err := a.config.allowlistAdd(value, user); err != nil {
		return err
	}
	a.reload()
	return nil
}

func (a *allowlistStore) remove(value string) error {
	value = strings.TrimSpace(value)
	if a.config == nil {
		return errors.New("配置库未初始化")
	}
	removed, err := a.config.allowlistRemove(value)
	if err != nil {
		return err
	}
	if !removed {
		return errors.New("要删除的条目不存在（启动参数里的条目不能在这里删）")
	}
	a.reload()
	return nil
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

// auditDB 在 main 里指向配置库；为空时退回内存，便于单元测试。
var (
	auditDB   *configStore
	auditMu   sync.Mutex
	auditMem  []auditEntry
)

func writeAuditTrail(action, user, detail string) {
	if auditDB != nil {
		auditDB.auditAppend(action, user, detail)
		return
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	auditMem = append(auditMem, auditEntry{
		At:     time.Now().Format("01-02 15:04:05"),
		Action: action,
		User:   user,
		Detail: detail,
	})
	if len(auditMem) > 200 {
		auditMem = auditMem[len(auditMem)-200:]
	}
}

func auditSnapshot() []auditEntry {
	if auditDB != nil {
		return auditDB.auditList(200)
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	items := make([]auditEntry, len(auditMem))
	copy(items, auditMem)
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
