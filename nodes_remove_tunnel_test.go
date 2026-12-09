package main

import (
	"net"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

// 删除节点必须把隧道一起关掉。
//
// 只删注册表里的对象、留着会话不动的话，agent 那边连接是好的，它没有理由
// 重连；controller 这边节点已经消失，这条隧道再也不会被用到。
func TestRemoveClosesTunnel(t *testing.T) {
	registry := newNodeRegistry()
	node, err := registry.Register("n1", "tok", "v0.1.20", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}

	serverSide, clientSide := net.Pipe()
	serverSession, err := yamux.Server(serverSide, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	clientSession, err := yamux.Client(clientSide, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	node.attachTunnel(serverSession, "v0.1.20", "1.2.3.4")
	if !node.hasTunnel() {
		t.Fatal("挂上会话后应当有隧道")
	}

	registry.Remove("n1")

	if registry.get("n1") != nil {
		t.Fatal("节点应当已从注册表移除")
	}
	if node.hasTunnel() {
		t.Fatal("删除后节点不应还持有隧道")
	}

	// 两端都要看到连接结束：controller 侧靠它释放资源，agent 侧靠它触发重连。
	waitClosed(t, "controller 侧", serverSession)
	waitClosed(t, "agent 侧", clientSession)
}

// 删除不存在的节点不能 panic，也不能动到别的节点。
func TestRemoveUnknownNodeIsNoop(t *testing.T) {
	registry := newNodeRegistry()
	other, err := registry.Register("keep", "tok", "v0.1.20", "")
	if err != nil {
		t.Fatal(err)
	}

	registry.Remove("missing")

	if registry.get("keep") == nil || registry.get("keep") != other {
		t.Fatal("删除不存在的节点不应影响其它节点")
	}
}

func waitClosed(t *testing.T, label string, session *yamux.Session) {
	t.Helper()
	select {
	case <-session.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatalf("%s 没有察觉连接关闭", label)
	}
}
