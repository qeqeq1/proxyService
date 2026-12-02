package main

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// 隧道必须能在 https 下完成 WebSocket 升级并双向传字节。
//
// 这里用一个自签名的 TLS 服务端模拟 controller：校验节点身份头、完成升级、
// 回显一条消息。覆盖三处：地址补端口、TLS ServerName、Upgrade 握手。
func TestDialTunnelOverTLS(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !websocket.IsWebSocketUpgrade(r) {
			t.Errorf("期望 WebSocket 升级，收到 %s %s", r.Method, r.URL.Path)
			http.Error(w, "want websocket", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/__agent__/tunnel" {
			t.Errorf("路径 = %s", r.URL.Path)
		}
		if r.Header.Get("X-Node-ID") != "test-node" || r.Header.Get("X-Node-Token") != "test-token" {
			t.Errorf("节点身份头不对：%v", r.Header)
		}
		conn, err := tunnelUpgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, message, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte("echo:"), message...))
	}))
	server.StartTLS()
	defer server.Close()

	caPath := filepath.Join(t.TempDir(), "ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := agentConfig{
		ControllerURL: strings.Replace(server.URL, "http://", "https://", 1),
		NodeID:        "test-node",
		Token:         "test-token",
		Version:       "v0.0.0",
		TLSCA:         caPath,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := dialTunnel(ctx, cfg)
	if err != nil {
		t.Fatalf("隧道连接失败: %v", err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 64)
	n, err := conn.Read(buffer)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if got := string(buffer[:n]); got != "echo:ping" {
		t.Fatalf("收到 %q，期望 echo:ping", got)
	}
}

// controller 侧的升级入口要真的把隧道挂到节点上。
func TestHandleAgentTunnelWebSocket(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("n1", "tok", "v1", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	server := &proxyServer{nodes: registry, agentToken: "tok"}
	httpServer := httptest.NewServer(http.HandlerFunc(server.handleAgentTunnel))
	defer httpServer.Close()

	header := http.Header{}
	header.Set("X-Node-ID", "n1")
	header.Set("X-Node-Token", "tok")
	header.Set("X-Node-Version", "v1")

	target := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/__agent__/tunnel"
	dialer := websocket.Dialer{Subprotocols: []string{tunnelSubprotocol}}
	conn, response, err := dialer.Dial(target, header)
	if err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	defer conn.Close()

	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("状态码 = %d，期望 101", response.StatusCode)
	}
	if got := conn.Subprotocol(); got != tunnelSubprotocol {
		t.Fatalf("子协议 = %q，期望 %q", got, tunnelSubprotocol)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if node := registry.get("n1"); node != nil && node.hasTunnel() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("隧道没有挂到节点上")
}

// 没有 Upgrade 头的普通请求必须被拒绝，不能当成隧道。
func TestHandleAgentTunnelRejectsPlainRequest(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("n1", "tok", "v1", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	server := &proxyServer{nodes: registry, agentToken: "tok"}
	httpServer := httptest.NewServer(http.HandlerFunc(server.handleAgentTunnel))
	defer httpServer.Close()

	request, err := http.NewRequest(http.MethodGet, httpServer.URL+"/__agent__/tunnel", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Node-ID", "n1")
	request.Header.Set("X-Node-Token", "tok")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("状态码 = %d，期望 405", response.StatusCode)
	}
}
