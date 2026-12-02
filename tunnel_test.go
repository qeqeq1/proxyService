package main

import (
	"bufio"
	"context"
	"io"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

// 隧道流的端到端转发：controller 开一条流说「连这个地址」，
// agent dial 后双向搬运，数据必须原样回显。
func TestTunnelStreamForwards(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()

	// 用内存管道模拟 controller 与 agent 之间的连接。
	serverSide, clientSide := net.Pipe()
	serverSession, err := yamux.Server(serverSide, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := yamux.Client(clientSide, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	runtime := newAgentRuntime(agentConfig{NodeID: "t1"})
	go acceptStreams(context.Background(), serverSession, runtime, log.New(io.Discard, "", 0))

	stream, err := clientSession.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	if _, err := stream.Write([]byte(echo.Addr().String() + "\n")); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(stream)
	ack, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ack, "OK") {
		t.Fatalf("确认行 = %q, 期望 OK", ack)
	}

	if _, err := stream.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 4)
	_ = stream.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(reader, buffer); err != nil {
		t.Fatal(err)
	}
	if string(buffer) != "ping" {
		t.Fatalf("回显 = %q", buffer)
	}
	if runtime.Tasks.Load() != 1 {
		t.Fatalf("tasks = %d, want 1", runtime.Tasks.Load())
	}
}

// 目标不可达时要回 ERR，而不是让调用方干等。
func TestTunnelStreamReportsDialFailure(t *testing.T) {
	serverSide, clientSide := net.Pipe()
	serverSession, err := yamux.Server(serverSide, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := yamux.Client(clientSide, tunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	runtime := newAgentRuntime(agentConfig{NodeID: "t2"})
	go acceptStreams(context.Background(), serverSession, runtime, log.New(io.Discard, "", 0))

	stream, err := clientSession.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	// 这个端口没有监听，dial 会失败。
	if _, err := stream.Write([]byte("127.0.0.1:1\n")); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(stream)
	_ = stream.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(line, "ERR") {
		t.Fatalf("确认行 = %q, 期望 ERR", line)
	}
}

// 没有隧道的节点不能被选中派发。
func TestNodeWithoutTunnelIsNotUsable(t *testing.T) {
	node := newNode("n1", "token")
	if node.hasTunnel() {
		t.Fatal("新建节点不应有隧道")
	}
	server := &proxyServer{nodes: newNodeRegistry()}
	if _, err := server.dialViaNode(context.Background(), node, "127.0.0.1:1"); err == nil {
		t.Fatal("没有隧道时 dial 必须报错")
	}
}
