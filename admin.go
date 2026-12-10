package main

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// adminStatus 是 /__admin__/api/status 的响应体。
// 只放计数与时间，不放任何 cookie 值。
type adminStatus struct {
	Version       string       `json:"version"`
	Uptime        string       `json:"uptime"`
	Sessions      int          `json:"sessions"`
	MaxSessions   int          `json:"maxSessions"`
	Requests      int64        `json:"requests"`
	SessionTTL    string       `json:"sessionTtl"`
	CredentialTTL string       `json:"credentialTtl"`
	Store         storeStats   `json:"store"`
	Limiter       limiterStats `json:"limiter"`
	// 最近一小时的冻结次数与最后一条，用于页面顶部告警。
	FreezeRecent   int    `json:"freezeRecent"`
	FreezeLast     string `json:"freezeLast,omitempty"`
	FreezeLastNode string `json:"freezeLastNode,omitempty"`
}

type sessionRow struct {
	ID          string `json:"id"`
	CreatedAt   string `json:"createdAt"`
	LastSeen    string `json:"lastSeen"`
	IdleSeconds int64  `json:"idleSeconds"`
	Cookies     int    `json:"cookies"`
	HasLogin    bool   `json:"hasLogin"`
	Requests    int64  `json:"requests"`
	Account     string `json:"account,omitempty"`
	RemoteIP    string `json:"remoteIp,omitempty"`
	UserAgent   string `json:"userAgent,omitempty"`
	// Dormant 表示这条只在凭据库里（内存会话已被清理），下次带 cookie 回来会恢复。
	Dormant bool `json:"dormant,omitempty"`
	// ExpiresIn 是罐子里最早到期的 cookie 还剩多久（空字符串表示没有限期）。
	ExpiresIn string `json:"expiresIn,omitempty"`
}

func (s *proxyServer) registerAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/__admin__", s.handleAdminPage)
	mux.HandleFunc("/__admin__/", s.handleAdminPage)
	mux.HandleFunc("/__admin__/api/status", s.handleAdminStatus)
	mux.HandleFunc("/__admin__/api/sessions", s.handleAdminSessions)
	mux.HandleFunc("/__admin__/api/metrics", s.handleAdminMetrics)
	mux.HandleFunc("/__admin__/api/insights", s.handleAdminInsights)
	mux.HandleFunc("/__admin__/api/kick", s.handleAdminKick)
	mux.HandleFunc("/__admin__/api/purge", s.handleAdminPurge)
	mux.HandleFunc("/__admin__/api/nodes", s.handleAdminNodes)
	mux.HandleFunc("/__admin__/api/requests", s.handleAdminRequests)
	mux.HandleFunc("/__admin__/api/requests/search", s.handleAdminRequestSearch)
	mux.HandleFunc("/__admin__/api/allowlist", s.handleAdminAllowlist)
	mux.HandleFunc("/__admin__/api/nodes/action", s.handleAdminNodeAction)
	mux.HandleFunc("/__admin__/api/freezes", s.handleAdminFreezes)
	mux.HandleFunc("/__admin__/api/settings", s.handleAdminSettings)
	mux.HandleFunc("/__admin__/api/credentials", s.handleAdminCredentials)
	mux.HandleFunc("/__admin__/api/system", s.handleAdminSystem)
	mux.HandleFunc("/__admin__/api/update", s.handleAdminUpdateInfo)
	mux.HandleFunc("/__admin__/api/update/check", s.handleAdminUpdateCheck)
	mux.HandleFunc("/__admin__/api/update/apply", s.handleAdminUpdateApply)
	mux.HandleFunc("/__admin__/api/freezes/body", s.handleAdminFreezeBody)
	mux.HandleFunc("/__admin__/login", s.handleAdminLogin)
	mux.HandleFunc("/__admin__/api/login", s.handleAdminLoginAPI)
	mux.HandleFunc("/__admin__/ui/", s.handleAdminUIAsset)
	mux.HandleFunc("/__admin__/logout", s.handleAdminLogout)
}

func (s *proxyServer) handleAdminPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.URL.Path == "/__admin__" {
		// 没有尾斜杠时，页面里的相对路径会解析成 /api/...；补上斜杠再渲染。
		http.Redirect(w, r, "/__admin__/", http.StatusMovedPermanently)
		return
	}
	if r.URL.Path != "/__admin__/" {
		// 其余 /__admin__/* 已经由更具体的路由处理；走到这里说明是未知路径。
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	page, err := adminPageHTML()
	if err != nil {
		http.Error(w, "后台页面缺失，请检查编译产物", http.StatusInternalServerError)
		return
	}
	// 入口不缓存：升级后打开就是新版本；静态资源文件名带哈希，可以长缓存。
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}

func (s *proxyServer) handleAdminStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.adminStatusSnapshot())
}

func (s *proxyServer) adminStatusSnapshot() adminStatus {
	s.mu.RLock()
	count := len(s.sessions)
	s.mu.RUnlock()
	status := adminStatus{
		Version:       version,
		Uptime:        time.Since(s.startedAt).Truncate(time.Second).String(),
		Sessions:      count,
		MaxSessions:   s.maxSessions,
		Requests:      s.requests.Load(),
		SessionTTL:    s.sessionTTL.String(),
		CredentialTTL: s.credentialTTL.String(),
		Limiter:       s.limiter.stats(),
	}
	if s.store != nil {
		status.Store = s.store.stats()
	}
	if s.freezes != nil {
		status.FreezeRecent, status.FreezeLast, status.FreezeLastNode = s.freezes.recentStats(time.Now())
	}
	return status
}

func (s *proxyServer) handleAdminMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if s.metrics == nil {
		writeJSON(w, http.StatusOK, metricsSnapshot{})
		return
	}
	// 跨度由前端切换；不认识的值在 snapshot 里回落到 1 小时。
	writeJSON(w, http.StatusOK, s.metrics.snapshot(r.URL.Query().Get("range")))
}

func (s *proxyServer) handleAdminSessions(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	now := time.Now()
	s.mu.RLock()
	rows := make([]sessionRow, 0, len(s.sessions))
	inMemory := make(map[string]struct{}, len(s.sessions))
	for id, session := range s.sessions {
		ip, userAgent, account := session.meta()
		inMemory[id] = struct{}{}
		row := sessionRow{
			ID:          shortID(id),
			CreatedAt:   session.createdAt.Format("2006-01-02 15:04:05"),
			LastSeen:    session.lastAccessAt.Format("2006-01-02 15:04:05"),
			IdleSeconds: int64(now.Sub(session.lastAccessAt).Seconds()),
			Cookies:     session.jar.count(),
			HasLogin:    session.hasActiveLogin(),
			Requests:    session.requests.Load(),
			Account:     account,
			RemoteIP:    ip,
			UserAgent:   userAgent,
		}
		if expiry := session.jar.credentialExpiry(); !expiry.IsZero() {
			row.ExpiresIn = expiry.Sub(now).Truncate(time.Minute).String()
		}
		rows = append(rows, row)
	}
	s.mu.RUnlock()

	// 内存里没有、凭据库里还留着的条目也列出来：重启后或长时间没人访问时，
	// 后台必须还能看到「这些人手里还有票」，否则等于看不见底盘。
	if s.store != nil {
		for _, entry := range s.store.list() {
			if _, ok := inMemory[entry.SessionID]; ok {
				continue
			}
			row := sessionRow{
				ID:          shortID(entry.SessionID),
				CreatedAt:   entry.CreatedAt.Format("2006-01-02 15:04:05"),
				LastSeen:    entry.LastSeen.Format("2006-01-02 15:04:05"),
				IdleSeconds: int64(now.Sub(entry.LastSeen).Seconds()),
				Cookies:     entry.Cookies,
				HasLogin:    entry.Cookies > 0,
				Account:     entry.Account,
				RemoteIP:    entry.RemoteIP,
				UserAgent:   entry.UserAgent,
				Dormant:     true,
			}
			if !entry.ExpiresAt.IsZero() {
				row.ExpiresIn = entry.ExpiresAt.Sub(now).Truncate(time.Minute).String()
			}
			rows = append(rows, row)
		}
	}

	// 过滤在服务端做：几千条会话一次全发下去，页面也渲染不动。
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	onlyLogged := r.URL.Query().Get("onlyLogged") == "1"
	if query != "" || onlyLogged {
		filtered := make([]sessionRow, 0, len(rows))
		for _, row := range rows {
			if onlyLogged && !row.HasLogin {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(row.Account), query) &&
				!strings.Contains(strings.ToLower(row.ID), query) &&
				!strings.Contains(strings.ToLower(row.RemoteIP), query) &&
				!strings.Contains(strings.ToLower(row.UserAgent), query) {
				continue
			}
			filtered = append(filtered, row)
		}
		rows = filtered
	}

	sortKey := r.URL.Query().Get("sort")
	descending := r.URL.Query().Get("order") == "desc"
	less := func(a, b sessionRow) bool { return a.IdleSeconds < b.IdleSeconds }
	switch sortKey {
	case "cookies":
		less = func(a, b sessionRow) bool { return a.Cookies < b.Cookies }
	case "requests":
		less = func(a, b sessionRow) bool { return a.Requests < b.Requests }
	case "account":
		less = func(a, b sessionRow) bool { return a.Account < b.Account }
	}
	sort.Slice(rows, func(a, b int) bool {
		if descending {
			return less(rows[b], rows[a])
		}
		return less(rows[a], rows[b])
	})

	page, pageSize := 1, 20
	if value, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && value > 0 {
		page = value
	}
	if value, err := strconv.Atoi(r.URL.Query().Get("pageSize")); err == nil && value > 0 {
		pageSize = value
	}
	if pageSize > 200 {
		pageSize = 200
	}
	total := len(rows)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": rows[start:end],
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
		"store":    s.adminStatusSnapshot().Store,
	})
}

func (s *proxyServer) handleAdminKick(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	target := strings.TrimSpace(r.URL.Query().Get("id"))
	if target == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少会话 id"})
		return
	}
	var kickedID string
	s.mu.Lock()
	for id := range s.sessions {
		if shortID(id) == target || id == target {
			delete(s.sessions, id)
			s.limiter.forget(id)
			kickedID = id
			break
		}
	}
	s.mu.Unlock()

	writeAuditTrail("session_kick", s.adminUser, target)
	// 「踢出」必须是彻底清除：只删内存、留着凭据库，用户一刷新就会恢复，
	// 看起来像没踢掉。所以内存和凭据库一起删。
	if kickedID != "" {
		if s.store != nil {
			s.store.remove(kickedID)
			_ = s.store.flush()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kicked": shortID(kickedID)})
		return
	}
	if s.store != nil {
		if id, ok := s.store.find(target); ok {
			s.store.remove(id)
			_ = s.store.flush()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kicked": shortID(id), "dormant": true})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "没有这个会话"})
}

// handleAdminPurge 主动踢掉空闲超过 older 的会话，对应「清理长时间不用的会话」。
func (s *proxyServer) handleAdminPurge(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("older"))
	if raw == "" {
		raw = "30m"
	}
	age, err := time.ParseDuration(raw)
	if err != nil || age <= 0 {
		// 允许只传分钟数，如 older=30。
		if minutes, convErr := strconv.Atoi(raw); convErr == nil && minutes > 0 {
			age = time.Duration(minutes) * time.Minute
		} else {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "older 需要是时长（如 30m）或分钟数"})
			return
		}
	}
	removed := s.purgeIdle(age)
	if removed > 0 && s.store != nil {
		_ = s.store.flush()
	}
	writeAuditTrail("session_purge", s.adminUser, "older="+age.String()+" removed="+strconv.Itoa(removed))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "purged": removed, "older": age.String()})
}

func (s *proxyServer) purgeIdle(age time.Duration) int {
	deadline := time.Now().Add(-age)
	removed := 0
	s.mu.Lock()
	for id, session := range s.sessions {
		if session.lastAccessAt.Before(deadline) {
			s.persistLocked(id, session)
			delete(s.sessions, id)
			s.limiter.forget(id)
			removed++
		}
	}
	s.mu.Unlock()
	return removed
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

// handleAdminRequests 返回最近请求的环形缓冲，新的在前。
func (s *proxyServer) handleAdminRequests(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	limit := 30
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 && value <= requestLogLimit {
			limit = value
		}
	}
	records := []requestRecord{}
	if s.recent != nil {
		records = s.recent.latest(limit)
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": records})
}
