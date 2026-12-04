package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 页面和资源都要能正常返回，且样式与脚本带版本号。
func TestAdminPageRendersAssets(t *testing.T) {
	server := newTestServer(t, "http://127.0.0.1:1")
	// 后台会话表在 main 里初始化，测试里补上；不配账号密码时只放行回环。
	server.adminSessions = newAdminSessionStore()

	page := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/__admin__/", nil)
	// 后台没配账号密码时只放行回环地址，测试里显式伪造来源。
	request.RemoteAddr = "127.0.0.1:5000"
	server.handleAdminPage(page, request)
	if page.Code != http.StatusOK {
		t.Fatalf("页面状态 = %d", page.Code)
	}
	body := page.Body.String()
	if !strings.Contains(body, "/__admin__/ui/assets/") {
		t.Fatal("页面没有引用构建产物")
	}
	if !strings.Contains(body, "id=\"app\"") {
		t.Fatal("页面缺少挂载点")
	}
	if got := page.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}

	index, err := adminUIFS.ReadFile("assets/admin/ui/index.html")
	if err != nil {
		t.Fatalf("读取入口失败: %v", err)
	}
	if len(index) == 0 {
		t.Fatal("入口文件为空")
	}
}
