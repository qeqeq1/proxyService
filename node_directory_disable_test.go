package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// 被禁用的节点仍然可以通过鉴权。
//
// 禁用是调度层面的意思（不派任务、不进选路），不是身份层面的。曾经这里返回
// 「节点已被禁用」，agent 的每次心跳与每次隧道重连都拿到 401，而重试不会让它
// 变好，于是一直重试：实测一台被禁用的节点每天产生 2600 行 401。
func TestAuthenticateAllowsDisabledNode(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	dir := newNodeDirectory(config)
	token, err := dir.Create("n1", "测试", "")
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if err := dir.Update("n1", nodeUpdate{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}

	record, err := dir.Authenticate("n1", token)
	if err != nil {
		t.Fatalf("禁用节点不应被 401 拒绝，实际报错：%v", err)
	}
	if record.Enabled {
		t.Fatal("返回的记录应当带着 Enabled=false")
	}
}

// 令牌不对仍然是身份问题，必须拒绝；而且报的不能是「已被禁用」。
func TestAuthenticateRejectsWrongTokenOnDisabledNode(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	dir := newNodeDirectory(config)
	if _, err := dir.Create("n1", "", ""); err != nil {
		t.Fatal(err)
	}
	disabled := false
	if err := dir.Update("n1", nodeUpdate{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}

	if _, err := dir.Authenticate("n1", "wrong-token"); err == nil {
		t.Fatal("令牌错误应当被拒绝")
	} else if !strings.Contains(err.Error(), "令牌不正确") {
		t.Fatalf("错误信息 = %q，期望提到令牌不正确", err.Error())
	}
}

func TestAuthenticateRejectsUnknownNode(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	dir := newNodeDirectory(config)
	if _, err := dir.Authenticate("nope", "tok"); err == nil {
		t.Fatal("未登记的节点应当被拒绝")
	}
}

// 被禁用的节点照样能建隧道，但建完必须立刻进入不选路的状态，
// 不能等下一次心跳才把 Enabled 同步过来。
func TestHandleAgentTunnelSyncsDisabledState(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	dir := newNodeDirectory(config)
	token, err := dir.Create("n1", "测试", "")
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if err := dir.Update("n1", nodeUpdate{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}

	registry := newNodeRegistry()
	server := &proxyServer{nodes: registry, nodeDir: dir}
	httpServer := httptest.NewServer(http.HandlerFunc(server.handleAgentTunnel))
	defer httpServer.Close()

	header := http.Header{}
	header.Set("X-Node-ID", "n1")
	header.Set("X-Node-Token", token)
	header.Set("X-Node-Version", "v1")

	target := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/__agent__/tunnel"
	dialer := websocket.Dialer{Subprotocols: []string{tunnelSubprotocol}}
	conn, response, err := dialer.Dial(target, header)
	if err != nil {
		t.Fatalf("禁用节点连隧道不应被拒绝，实际：%v", err)
	}
	defer conn.Close()
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("状态码 = %d，期望 101", response.StatusCode)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if node := registry.get("n1"); node != nil && node.hasTunnel() {
			if got := registry.Pick("s1"); got != nil {
				t.Fatalf("禁用节点建了隧道后仍被选路：%s", got.ID)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("隧道没有挂到节点上")
}
