package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/hashicorp/yamux"
)

// 节点回 ERR 时必须返回 errNodeDial，上层据此换节点重试。
func TestDialViaNodeReportsDialFailure(t *testing.T) {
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

	node := newNode("n1", "tok")
	node.attachTunnel(clientSession, "v1", "1.2.3.4")

	go func() {
		stream, err := agentSession.AcceptStream()
		if err != nil {
			return
		}
		defer stream.Close()
		reader := bufio.NewReader(stream)
		_, _ = reader.ReadString('\n')
		fmt.Fprint(stream, "ERR dial tcp 202.119.88.52:443: i/o timeout\n")
	}()

	server := &proxyServer{}
	if _, err := server.dialViaNode(context.Background(), node, "ehall2.njust.edu.cn:443"); !errors.Is(err, errNodeDial) {
		t.Fatalf("err = %v，期望 errNodeDial", err)
	}
}
