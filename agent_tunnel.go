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

// 上游拨号单独用更短的超时：连不上就尽快回报 ERR，让 controller 换节点。
// 校内地址正常在 100 毫秒内响应，6 秒足够区分「慢」和「不通」。
const upstreamDialTimeout = 6 * time.Second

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

	upstream, err := net.DialTimeout("tcp", target, upstreamDialTimeout)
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

// jitter 给退避加 0 到 1 秒的随机抖动。
func jitter(base time.Duration) time.Duration {
	if base <= 0 {
		return 500 * time.Millisecond
	}
	extra := time.Duration(time.Now().UnixNano()%1000) * time.Millisecond
	return base + extra
}
