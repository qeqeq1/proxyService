package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/hashicorp/yamux"
)

// agent 侧的隧道循环。
//
// 一条 yamux 会话承载所有上游连接：controller 开一条流就是「帮我连 host:port」。
// agent 只做 dial 与字节搬运，不解析 HTTP，也看不到 TLS 之后的内容。

const tunnelDialTimeout = 15 * time.Second

// runAgentTunnel 维持一条到 controller 的隧道，断了就重连。
//
// 重连带指数退避与抖动：多个 agent 同时掉线时不要一起回来把 controller 打尖峰。
func runAgentTunnel(ctx context.Context, cfg agentConfig, runtime *agentRuntime, logger *log.Logger) {
	backoff := time.Second
	for ctx.Err() == nil {
		conn, err := dialTunnel(ctx, cfg)
		if err != nil {
			runtime.setError("隧道连接失败：" + err.Error())
			logger.Printf("隧道连接失败：%v", err)
			sleepContext(ctx, jitter(backoff))
			if backoff < 20*time.Second {
				backoff *= 2
			}
			continue
		}

		backoff = time.Second
		runtime.setTunnel(true)
		logger.Printf("隧道已建立，controller=%s", parseNodeURL(cfg.ControllerURL))

		session, err := yamux.Client(conn, tunnelConfig())
		if err != nil {
			runtime.setTunnel(false)
			logger.Printf("yamux 初始化失败：%v", err)
			_ = conn.Close()
			sleepContext(ctx, jitter(backoff))
			continue
		}

		acceptStreams(ctx, session, runtime, logger)
		runtime.setTunnel(false)
		_ = session.Close()
		_ = conn.Close()
		if ctx.Err() != nil {
			return
		}
		logger.Printf("隧道断开，准备重连")
		sleepContext(ctx, jitter(backoff))
	}
}

// acceptStreams 处理会话上的每条流，直到会话结束。
func acceptStreams(ctx context.Context, session *yamux.Session, runtime *agentRuntime, logger *log.Logger) {
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return
		}
		go func() {
			defer stream.Close()
			if err := serveTunnelStream(stream, runtime); err != nil {
				logger.Printf("隧道流结束：%v", err)
			}
		}()
	}
}

// serveTunnelStream 读目标地址，dial 成功后双向转发。
func serveTunnelStream(stream *yamux.Stream, runtime *agentRuntime) error {
	reader := bufio.NewReader(stream)
	line, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	target := strings.TrimSpace(line)
	if target == "" {
		_, _ = stream.Write([]byte("ERR 目标为空\n"))
		return errors.New("目标为空")
	}

	upstream, err := net.DialTimeout("tcp", target, tunnelDialTimeout)
	if err != nil {
		runtime.Failures.Add(1)
		runtime.setError("连接 " + target + " 失败：" + err.Error())
		_, _ = stream.Write([]byte("ERR " + err.Error() + "\n"))
		return err
	}
	defer upstream.Close()

	if _, err := stream.Write([]byte("OK\n")); err != nil {
		return err
	}

	runtime.Tasks.Add(1)
	// 双向转发，任一方向结束就整体收尾。
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, reader)
		if tcp, ok := upstream.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(stream, upstream)
		done <- struct{}{}
	}()
	<-done
	return nil
}

// dialTunnel 用 CONNECT 拿到裸连接。
//
// 手写请求行而不是构造 http.Request：标准库对 CONNECT 的 URI 处理有特殊分支，
// 手写更可控，也方便带上节点身份头。
// tunnelAddress 把 controller 地址转成 host:port。
//
// url.Parse 不会补默认端口：https://example.com 的 Host 就是裸域名，
// 直接拿它去 net.Dial 会报 "missing port in address"。
func tunnelAddress(parsed *url.URL) (string, error) {
	if parsed == nil || parsed.Hostname() == "" {
		return "", errors.New("controller 地址缺少 host")
	}
	if port := parsed.Port(); port != "" {
		return net.JoinHostPort(parsed.Hostname(), port), nil
	}
	port := "80"
	if parsed.Scheme == "https" {
		port = "443"
	}
	return net.JoinHostPort(parsed.Hostname(), port), nil
}

func dialTunnel(ctx context.Context, cfg agentConfig) (net.Conn, error) {
	parsed, err := url.Parse(cfg.ControllerURL)
	if err != nil {
		return nil, err
	}
	host, err := tunnelAddress(parsed)
	if err != nil {
		return nil, err
	}

	dialer := &net.Dialer{Timeout: tunnelDialTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}

	conn := raw
	if parsed.Scheme == "https" {
		tlsConfig, err := agentTLSConfig(cfg)
		if err != nil {
			_ = raw.Close()
			return nil, err
		}
		// tls.Client 不会像 http.Transport 那样从请求地址推导 ServerName，
		// 不显式设置就报 "either ServerName or InsecureSkipVerify must be specified"。
		tlsConfig.ServerName = parsed.Hostname()
		tlsConn := tls.Client(raw, tlsConfig)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("TLS 握手失败: %w", err)
		}
		conn = tlsConn
	}

	request := fmt.Sprintf(
		"CONNECT %s HTTP/1.1\r\nHost: %s\r\nX-Node-ID: %s\r\nX-Node-Token: %s\r\nX-Node-Version: %s\r\n\r\n",
		tunnelPath(parsed), host, cfg.NodeID, cfg.Token, cfg.Version,
	)
	if _, err := conn.Write([]byte(request)); err != nil {
		_ = conn.Close()
		return nil, err
	}

	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !strings.Contains(status, " 200") {
		// 把服务端的错误体读出来，便于定位是令牌错还是节点被删。
		rest, _ := io.ReadAll(io.LimitReader(reader, 512))
		_ = conn.Close()
		return nil, fmt.Errorf("controller 拒绝隧道: %s %s", strings.TrimSpace(status), strings.TrimSpace(string(rest)))
	}
	// 吃掉响应头剩余部分（最后是空行）。
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	// 此时 reader 里可能已经有 yamux 的数据，用包装保留缓冲。
	return &prefixedConn{Conn: conn, reader: reader}, nil
}

func tunnelPath(parsed *url.URL) string {
	if parsed.Path != "" && parsed.Path != "/" {
		return strings.TrimRight(parsed.Path, "/") + "/__agent__/tunnel"
	}
	return "/__agent__/tunnel"
}

// agentTLSConfig 组装连 controller 的 TLS 配置，支持 mTLS。
func agentTLSConfig(cfg agentConfig) (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.TLSCert != "" {
		certificate, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
		if err != nil {
			return nil, fmt.Errorf("加载客户端证书失败: %w", err)
		}
		config.Certificates = []tls.Certificate{certificate}
	}
	if cfg.TLSCA != "" {
		pem, err := os.ReadFile(cfg.TLSCA)
		if err != nil {
			return nil, fmt.Errorf("读取 CA 失败: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("CA 文件里没有可用的证书")
		}
		config.RootCAs = pool
	}
	return config, nil
}

// prefixedConn 把 bufio 已预读的数据接回来。
type prefixedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *prefixedConn) Read(buffer []byte) (int, error) {
	return c.reader.Read(buffer)
}

// jitter 给退避加 0 到 1 秒的随机抖动。
func jitter(base time.Duration) time.Duration {
	if base <= 0 {
		return 500 * time.Millisecond
	}
	extra := time.Duration(time.Now().UnixNano()%1000) * time.Millisecond
	return base + extra
}
