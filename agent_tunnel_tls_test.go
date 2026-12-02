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
)

// 隧道必须能在 https 下完成 TLS 握手并跑通 CONNECT。
//
// 这里用一个自签名的 TLS 服务端模拟 controller：先握手，再收 CONNECT，
// 回 200，然后原样回显一行数据。之前两个问题都会卡在这条路径上：
//  1. 地址不带端口时 net.Dial 直接报错；
//  2. tls.Client 没设 ServerName 时握手失败。
func TestDialTunnelOverTLS(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Errorf("期望 CONNECT，收到 %s", r.Method)
			http.Error(w, "want CONNECT", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/__agent__/tunnel" {
			t.Errorf("路径 = %s", r.URL.Path)
		}
		if r.Header.Get("X-Node-ID") != "test-node" || r.Header.Get("X-Node-Token") != "test-token" {
			t.Errorf("节点身份头不对：%v", r.Header)
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("连接不支持接管")
			return
		}
		conn, buffered, err := hijacker.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		buffered.WriteString("HTTP/1.1 200 OK\r\n\r\n")
		buffered.Flush()
		line, _ := buffered.ReadString('\n')
		buffered.WriteString("echo:" + line)
		buffered.Flush()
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

	if _, err := conn.Write([]byte("ping\n")); err != nil {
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
	if got := string(buffer[:n]); got != "echo:ping\n" {
		t.Fatalf("收到 %q，期望 echo:ping", got)
	}
}
