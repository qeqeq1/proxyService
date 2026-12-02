package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// 隧道的传输层用 WebSocket，而不是 HTTP CONNECT。
//
// CONNECT 是正向代理语义，反向代理默认不转发；WebSocket 的 Upgrade 是反代
// 普遍支持的，nginx 加三行 proxy_set_header 就能透传。
//
// 握手交给 gorilla/websocket，帧格式也由它处理。升级完成后把消息流包装成
// net.Conn 交给 yamux，上层协议不需要感知 WebSocket。

const tunnelSubprotocol = "njust-yamux"

// tunnelUpgrader 只做协议升级，来源检查交给令牌鉴权。
var tunnelUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	Subprotocols:    []string{tunnelSubprotocol},
	CheckOrigin:     func(*http.Request) bool { return true },
}

// wsConn 把 WebSocket 的消息流包装成字节流。
//
// gorilla 的读接口按消息切分，Read 需要跨消息拼接；写方向加锁，
// 因为 yamux 会从多个 goroutine 写同一条会话。
type wsConn struct {
	conn    *websocket.Conn
	reader  io.Reader
	readMu  sync.Mutex
	writeMu sync.Mutex
}

func newWSConn(conn *websocket.Conn) *wsConn {
	return &wsConn{conn: conn}
}

func (c *wsConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	for {
		if c.reader == nil {
			_, reader, err := c.conn.NextReader()
			if err != nil {
				return 0, err
			}
			c.reader = reader
		}
		n, err := c.reader.Read(p)
		if errors.Is(err, io.EOF) {
			c.reader = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (c *wsConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if err := c.conn.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *wsConn) Close() error { return c.conn.Close() }

func (c *wsConn) LocalAddr() net.Addr { return c.conn.LocalAddr() }

func (c *wsConn) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }

func (c *wsConn) SetDeadline(t time.Time) error {
	if err := c.conn.SetReadDeadline(t); err != nil {
		return err
	}
	return c.conn.SetWriteDeadline(t)
}

func (c *wsConn) SetReadDeadline(t time.Time) error { return c.conn.SetReadDeadline(t) }

func (c *wsConn) SetWriteDeadline(t time.Time) error { return c.conn.SetWriteDeadline(t) }

// tunnelWebSocketURL 把 controller 的 HTTP 地址换成隧道用的 ws 地址。
func tunnelWebSocketURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	switch parsed.Scheme {
	case "https":
		parsed.Scheme = "wss"
	case "http":
		parsed.Scheme = "ws"
	default:
		return nil, fmt.Errorf("不支持的 controller 协议: %s", parsed.Scheme)
	}
	parsed.Path = tunnelPath(parsed)
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed, nil
}

// dialTunnel 与 controller 建立 WebSocket 隧道，返回可直接交给 yamux 的连接。
func dialTunnel(ctx context.Context, cfg agentConfig) (net.Conn, error) {
	parsed, err := url.Parse(cfg.ControllerURL)
	if err != nil {
		return nil, err
	}
	target, err := tunnelWebSocketURL(cfg.ControllerURL)
	if err != nil {
		return nil, err
	}
	address, err := tunnelAddress(parsed)
	if err != nil {
		return nil, err
	}

	dialer := websocket.Dialer{
		HandshakeTimeout: tunnelDialTimeout,
		Subprotocols:     []string{tunnelSubprotocol},
		NetDialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			// 地址由 tunnelAddress 统一补默认端口，不走 gorilla 自己的拼接。
			return (&net.Dialer{Timeout: tunnelDialTimeout}).DialContext(ctx, network, address)
		},
	}
	if parsed.Scheme == "https" {
		tlsConfig, err := agentTLSConfig(cfg)
		if err != nil {
			return nil, err
		}
		// gorilla 不会替我们补 ServerName，这里显式设置。
		tlsConfig.ServerName = parsed.Hostname()
		dialer.TLSClientConfig = tlsConfig
	}

	headers := http.Header{}
	headers.Set("X-Node-ID", cfg.NodeID)
	headers.Set("X-Node-Token", cfg.Token)
	if cfg.Version != "" {
		headers.Set("X-Node-Version", cfg.Version)
	}

	conn, response, err := dialer.DialContext(ctx, target.String(), headers)
	if err != nil {
		if response != nil {
			return nil, fmt.Errorf("controller 拒绝隧道: %s", response.Status)
		}
		return nil, err
	}
	return newWSConn(conn), nil
}
