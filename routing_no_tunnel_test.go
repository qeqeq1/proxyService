package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

// 节点还在注册表里、隧道已经断了，是这次线上事故的形态：
// 心跳把节点重建出来，隧道没有跟着重建，于是每个请求都被拒。
// 这种情况必须按「这个节点不可用」处理，不能让整条链路失败。
func TestRoutingSkipsNodeWithoutTunnel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	registry := newNodeRegistry()
	if _, err := registry.Register("dead", "token", "v1", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}

	server := &proxyServer{nodes: registry}
	server.multiExit.Store(true)
	server.failClosed.Store(false)

	transport := &routingTransport{owner: server, direct: http.DefaultTransport}
	request, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatalf("节点没有隧道时应回落直连，实际失败: %v", err)
	}
	response.Body.Close()
}

// fail-closed 打开时仍然要拒绝，但错误必须是「隧道不可用」，
// 而不是更早的「没有出口」——两者对应的处置完全不同。
func TestRoutingFailsClosedOnNodeWithoutTunnel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	registry := newNodeRegistry()
	if _, err := registry.Register("dead", "token", "v1", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}

	server := &proxyServer{nodes: registry}
	server.multiExit.Store(true)
	server.failClosed.Store(true)

	transport := &routingTransport{owner: server, direct: http.DefaultTransport}
	request, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(request); !errors.Is(err, errNoTunnel) {
		t.Fatalf("err = %v，期望 errNoTunnel", err)
	}
}

// 没有隧道、隧道已关闭、会话被清掉，三种状态都要归到 errNoTunnel，
// 否则上层认不出来，不会去换节点。
func TestDialViaNodeWithoutTunnelIsRetryable(t *testing.T) {
	node := newNode("n1", "tok")
	server := &proxyServer{}
	if _, err := server.dialViaNode(context.Background(), node, "ehall2.njust.edu.cn:443"); !errors.Is(err, errNoTunnel) {
		t.Fatalf("没有隧道时 err = %v，期望 errNoTunnel", err)
	}

	clientConn, agentConn := net.Pipe()
	agentSession, err := yamux.Server(agentConn, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	clientSession, err := yamux.Client(clientConn, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	node.attachTunnel(clientSession, "v1", "1.2.3.4")
	_ = clientSession.Close()
	_ = agentSession.Close()

	// yamux 的关闭是异步的，给收尾一点时间再判。
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, err := server.dialViaNode(context.Background(), node, "ehall2.njust.edu.cn:443")
		if errors.Is(err, errNoTunnel) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("会话关闭后 err = %v，期望 errNoTunnel", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// 有活隧道的节点不能被当成失联删掉：删掉节点对象会把它正在用的隧道孤立，
// agent 那边不报错，于是永远不重连。
func TestCleanupKeepsNodeWithLiveTunnel(t *testing.T) {
	registry := newNodeRegistry()
	node, err := registry.Register("n1", "tok", "v1", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}

	clientConn, agentConn := net.Pipe()
	agentSession, err := yamux.Server(agentConn, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer agentSession.Close()
	clientSession, err := yamux.Client(clientConn, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()
	node.attachTunnel(clientSession, "v1", "1.2.3.4")

	if removed := registry.Cleanup(time.Now().Add(2 * nodeIdleTTL)); len(removed) != 0 {
		t.Fatalf("有活隧道的节点被清理: %v", removed)
	}
	if registry.get("n1") == nil {
		t.Fatal("节点应保留")
	}
}
