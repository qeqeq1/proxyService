package main

import (
	"net/http/httptest"
	"testing"
)

// nginx 后面 RemoteAddr 恒为 127.0.0.1，打开 trustProxyHeaders 后必须取真实来源。
//
// 之前 requestIP 只读 RemoteAddr，导致后台节点表的出口 IP 全是 127.0.0.1，
// 后台登录的失败计数也把所有客户端算成同一个来源。
func TestRequestIPUsesForwardedHeaderWhenTrusted(t *testing.T) {
	server := &proxyServer{}
	server.trustProxyHeaders.Store(true)

	request := httptest.NewRequest("POST", "/__agent__/poll", nil)
	request.RemoteAddr = "127.0.0.1:34567"
	request.Header.Set("X-Forwarded-For", "82.157.163.150, 127.0.0.1")

	if got := server.requestIP(request); got != "82.157.163.150" {
		t.Fatalf("requestIP = %q，期望 82.157.163.150", got)
	}
}

// 只给 X-Real-IP 时也要能取到。
func TestRequestIPFallsBackToRealIP(t *testing.T) {
	server := &proxyServer{}
	server.trustProxyHeaders.Store(true)

	request := httptest.NewRequest("POST", "/__agent__/poll", nil)
	request.RemoteAddr = "127.0.0.1:34567"
	request.Header.Set("X-Real-IP", "43.153.81.212")

	if got := server.requestIP(request); got != "43.153.81.212" {
		t.Fatalf("requestIP = %q，期望 43.153.81.212", got)
	}
}

// 没开信任头时不许认 X-Forwarded-For：那个头客户端可以随便写。
func TestRequestIPIgnoresForwardedHeaderByDefault(t *testing.T) {
	server := &proxyServer{}

	request := httptest.NewRequest("POST", "/__agent__/poll", nil)
	request.RemoteAddr = "127.0.0.1:34567"
	request.Header.Set("X-Forwarded-For", "1.2.3.4")

	if got := server.requestIP(request); got != "127.0.0.1" {
		t.Fatalf("默认不应信任代理头，得到 %q", got)
	}
}
