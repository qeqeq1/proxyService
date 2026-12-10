package main

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// 后台登录：账号密码换一个 HttpOnly 的会话 Cookie，不再用 Basic Auth。
//
// 为什么不用 Basic：浏览器会把凭据缓存在标签页生命周期里，退出没有明确动作，
// 也无法在服务端主动失效。改成会话 Cookie 后，服务端可以随时清空全部登录态。
const (
	adminCookieName   = "njust_admin_session"
	adminSessionTTL   = 8 * time.Hour
	adminLoginWindow  = time.Minute
	adminLoginMaxFail = 5
)

type adminSessionStore struct {
	mu       sync.Mutex
	sessions map[string]time.Time
	lastGC   time.Time
}

func newAdminSessionStore() *adminSessionStore {
	return &adminSessionStore{
		sessions: make(map[string]time.Time),
		lastGC:   time.Now(),
	}
}

func (s *adminSessionStore) create() string {
	token := randomID() + randomID()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[token] = time.Now().Add(adminSessionTTL)
	s.gcLocked(time.Now())
	return token
}

func (s *adminSessionStore) valid(token string) bool {
	if token == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	expiry, ok := s.sessions[token]
	if !ok {
		return false
	}
	if time.Now().After(expiry) {
		delete(s.sessions, token)
		return false
	}
	return true
}

func (s *adminSessionStore) drop(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
}

func (s *adminSessionStore) dropAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = make(map[string]time.Time)
}

func (s *adminSessionStore) gcLocked(now time.Time) {
	if now.Sub(s.lastGC) < 10*time.Minute {
		return
	}
	s.lastGC = now
	for token, expiry := range s.sessions {
		if now.After(expiry) {
			delete(s.sessions, token)
		}
	}
}

// loginGuard 限制单 IP 的失败次数，避免后台密码被在线爆破。
type loginGuard struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempt
}

type loginAttempt struct {
	count   int
	resetAt time.Time
}

func newLoginGuard() *loginGuard {
	return &loginGuard{attempts: make(map[string]*loginAttempt)}
}

func (g *loginGuard) allow(ip string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	attempt := g.attempts[ip]
	if attempt == nil || now.After(attempt.resetAt) {
		g.attempts[ip] = &loginAttempt{resetAt: now.Add(adminLoginWindow)}
		return true
	}
	return attempt.count < adminLoginMaxFail
}

func (g *loginGuard) fail(ip string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	attempt := g.attempts[ip]
	if attempt == nil || now.After(attempt.resetAt) {
		g.attempts[ip] = &loginAttempt{count: 1, resetAt: now.Add(adminLoginWindow)}
		return
	}
	attempt.count++
}

func (g *loginGuard) clear(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.attempts, ip)
}

// requireAdmin 校验会话 Cookie；未登录时 API 返回 401，页面重定向到登录页。
func (s *proxyServer) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if s.adminLoggedIn(r) {
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/__admin__/api/") {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "需要登录"})
		return false
	}
	http.Redirect(w, r, "/__admin__/login", http.StatusSeeOther)
	return false
}

func (s *proxyServer) adminLoggedIn(r *http.Request) bool {
	if s.adminSessions == nil {
		return false
	}
	// 没有配置账号密码时，只放行回环，保持和旧行为一致。
	if s.adminUser == "" || s.adminPass == "" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return false
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	}
	cookie, err := r.Cookie(adminCookieName)
	if err != nil {
		return false
	}
	return s.adminSessions.valid(cookie.Value)
}

// handleAdminLogin 渲染登录页并处理提交。
func (s *proxyServer) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	if s.adminUser == "" || s.adminPass == "" {
		// 没配账号密码：回环用户直接进后台，公网访问拿不到凭据。
		if s.adminLoggedIn(r) {
			http.Redirect(w, r, "/__admin__/", http.StatusSeeOther)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("后台未配置账号密码，只允许本机访问。"))
		return
	}

	ip := s.requestIP(r)

	if r.Method == http.MethodPost {
		if !s.loginGuard.allow(ip, time.Now()) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(adminLoginPage("尝试次数过多，请一分钟后再试")))
			return
		}
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(adminLoginPage("表单格式不正确")))
			return
		}
		user := r.PostFormValue("username")
		pass := r.PostFormValue("password")
		if subtle.ConstantTimeCompare([]byte(user), []byte(s.adminUsername())) != 1 ||
			!s.verifyAdminPassword(pass) {
			s.loginGuard.fail(ip, time.Now())
			writeAuditTrail("login_failed", user, ip)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(adminLoginPage("账号或密码不正确")))
			return
		}

		s.loginGuard.clear(ip)
		token := s.adminSessions.create()
		writeAuditTrail("login_ok", user, ip)
		http.SetCookie(w, &http.Cookie{
			Name:     adminCookieName,
			Value:    token,
			Path:     "/__admin__",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   s.adminCookieSecure(r),
			MaxAge:   int(adminSessionTTL.Seconds()),
		})
		http.Redirect(w, r, "/__admin__/", http.StatusSeeOther)
		return
	}

	// 登录页由前端渲染，这里只给入口。
	page, err := adminPageHTML()
	if err != nil {
		http.Error(w, "后台页面缺失，请检查编译产物", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}

// handleAdminLoginAPI 供前端以 JSON 提交登录，成功后就地写入会话 Cookie。
func (s *proxyServer) handleAdminLoginAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.adminUser == "" && s.adminPass == "" && s.config == nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "后台未配置账号密码，只允许本机访问"})
		return
	}

	ip := s.requestIP(r)
	if !s.loginGuard.allow(ip, time.Now()) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "尝试次数过多，请一分钟后再试"})
		return
	}

	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}

	if subtle.ConstantTimeCompare([]byte(request.Username), []byte(s.adminUsername())) != 1 ||
		!s.verifyAdminPassword(request.Password) {
		s.loginGuard.fail(ip, time.Now())
		writeAuditTrail("login_failed", request.Username, ip)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "账号或密码不正确"})
		return
	}

	s.loginGuard.clear(ip)
	token := s.adminSessions.create()
	writeAuditTrail("login_ok", request.Username, ip)
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    token,
		Path:     "/__admin__",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.adminCookieSecure(r),
		MaxAge:   int(adminSessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleAdminLogout 清掉服务端会话并删除 Cookie。
func (s *proxyServer) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(adminCookieName); err == nil {
		s.adminSessions.drop(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    "",
		Path:     "/__admin__",
		HttpOnly: true,
		MaxAge:   -1,
	})
	http.Redirect(w, r, "/__admin__/login", http.StatusSeeOther)
}

// adminCookieSecure 在 HTTPS 反代后面给 Cookie 加 Secure。
func (s *proxyServer) adminCookieSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func adminLoginPage(message string) string {
	hint := ""
	if message != "" {
		hint = `<p class="err">` + message + `</p>`
	}
	return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>登录 · NJUST 代理后台</title>
<style>
  * { box-sizing: border-box; }
  body { margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
         font: 14px/1.6 -apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
         background: #f5f5f7; color: #1d1d1f; }
  form { width: 320px; background: #fff; border: 1px solid #e5e5ea; border-radius: 12px; padding: 24px; }
  h1 { margin: 0 0 4px; font-size: 17px; font-weight: 600; }
  p.sub { margin: 0 0 18px; color: #6e6e73; font-size: 12px; }
  p.err { margin: 0 0 12px; color: #d92d20; font-size: 12px; }
  label { display: block; font-size: 12px; color: #6e6e73; margin-bottom: 6px; }
  input { width: 100%; padding: 9px 10px; margin-bottom: 14px; border: 1px solid #d2d2d7;
          border-radius: 8px; font-size: 14px; background: #fff; }
  input:focus { outline: none; border-color: #1a56db; }
  button { width: 100%; padding: 10px; border: 0; border-radius: 8px; background: #1a56db;
           color: #fff; font-size: 14px; cursor: pointer; }
</style>
</head>
<body>
<form method="post" action="/__admin__/login">
  <h1>NJUST 代理后台</h1>
  <p class="sub">使用管理员账号登录</p>
  ` + hint + `
  <label for="username">账号</label>
  <input id="username" name="username" autocomplete="username" autofocus>
  <label for="password">密码</label>
  <input id="password" name="password" type="password" autocomplete="current-password">
  <button type="submit">登录</button>
</form>
</body>
</html>`
}
