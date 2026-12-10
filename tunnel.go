package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
)

// 多出口的隧道模式。
//
// agent 主动连 controller，在一条连接上跑 yamux：controller 每需要一个上游连接，
// 就在这条会话上开一条流，告诉 agent「连 host:port」，agent dial 后双向转发。
//
// 与旧的任务派发模式相比，安全边界完全不同：
//   - TLS 在 controller 与上游之间完成，agent 看到的是 TLS 记录，拿不到 cookie；
//   - agent 无法伪造响应，改动任何字节都会让 TLS 校验失败；
//   - controller 侧不再需要逐跳重建请求，标准库的 http.Client 直接处理重定向与 Set-Cookie。

// tunnelConfig 是两端共用的 yamux 参数。
//
// 弱设备上要省资源：关闭日志、缩短保活、放小窗口。窗口太大会让每个流都预留缓冲区，
// agent 同时开几十条流时内存涨得很快。
func tunnelConfig() *yamux.Config {
	config := yamux.DefaultConfig()
	config.LogOutput = io.Discard
	config.EnableKeepAlive = true
	config.KeepAliveInterval = 20 * time.Second
	config.ConnectionWriteTimeout = 20 * time.Second
	config.StreamCloseTimeout = 2 * time.Minute
	config.MaxStreamWindowSize = 512 * 1024
	config.AcceptBacklog = 128
	return config
}

// handleAgentTunnel 处理 agent 主动建立的隧道连接。
//
// 优先用 WebSocket 升级：反向代理普遍支持 Upgrade，而 CONNECT 会被 nginx 拒绝。
// 保留 CONNECT 分支，供直连 controller 端口的旧 agent 使用。
func (s *proxyServer) handleAgentTunnel(w http.ResponseWriter, r *http.Request) {
	if s.nodes == nil {
		http.NotFound(w, r)
		return
	}

	nodeID := strings.TrimSpace(r.Header.Get("X-Node-ID"))
	token := strings.TrimSpace(r.Header.Get("X-Node-Token"))
	if err := s.authenticateNode(nodeID, token); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	// 鉴权通过就保证注册表里有这个节点。断线重连时节点可能刚被清理掉，
	// 若这里查不到就直接关会话，agent 会陷进「连上就断」的循环。
	registered, err := s.nodes.Register(nodeID, token, r.Header.Get("X-Node-Version"), s.requestIP(r))
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	// 启用状态要在这里同步一次：被禁用的节点也能建隧道（禁用说的是不派任务，
	// 不是不许上线），但必须立刻进入不选路的状态，不能等下一次心跳。
	s.applyNodeLimits(registered)

	var conn net.Conn
	switch {
	case websocket.IsWebSocketUpgrade(r):
		upgraded, err := tunnelUpgrader.Upgrade(w, r, nil)
		if err != nil {
			// Upgrade 失败时响应已经写出，这里不再追加内容。
			return
		}
		conn = newWSConn(upgraded)
	case r.Method == http.MethodConnect:
		hijacked, err := hijackConnect(w)
		if err != nil {
			return
		}
		conn = hijacked
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	s.serveTunnel(conn, nodeID, r.Header.Get("X-Node-Version"), s.requestIP(r))
}

// hijackConnect 完成旧版 CONNECT 握手，返回脱离 HTTP 生命周期的连接。
func hijackConnect(w http.ResponseWriter) (net.Conn, error) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "连接不支持升级"})
		return nil, errors.New("连接不支持接管")
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return nil, err
	}
	if _, err := buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := buffered.Flush(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// serveTunnel 在已升级的连接上跑 yamux，阻塞到会话结束。
func (s *proxyServer) serveTunnel(conn net.Conn, nodeID, version, publicIP string) {
	started := time.Now()
	session, err := yamux.Server(conn, tunnelConfig())
	if err != nil {
		log.Printf("[tunnel] %s 建会话失败：%v", nodeID, err)
		_ = conn.Close()
		return
	}

	node := s.nodes.get(nodeID)
	if node == nil {
		// 鉴权通过但节点不在线（刚被删除），直接断开。
		log.Printf("[tunnel] %s 鉴权通过但节点已不在注册表，断开", nodeID)
		_ = session.Close()
		return
	}
	node.attachTunnel(session, version, publicIP)
	log.Printf("[tunnel] %s 建立，来源 %s，版本 %s", nodeID, publicIP, version)

	// 阻塞到会话结束；期间 http.Server 不再管这条连接。
	<-session.CloseChan()

	node.clearTunnel(session)
	_ = session.Close()
	// 断开原因分不出来（对端关闭、保活超时、被 Remove 主动关），
	// 至少把持续时长留下来，便于对上「隧道断了多久才开始恢复」。
	log.Printf("[tunnel] %s 断开，持续 %s", nodeID, time.Since(started).Round(time.Second))
}

// attachTunnel 用新会话替换旧会话，旧的一并关闭，避免流留在废弃连接上。
func (n *agentNode) attachTunnel(session *yamux.Session, version, publicIP string) {
	n.mu.Lock()
	previous := n.tunnel
	n.tunnel = session
	if version != "" {
		n.Version = version
	}
	if publicIP != "" {
		n.PublicIP = publicIP
	}
	n.LastSeen = time.Now()
	n.State = "healthy"
	n.DrainUntil = time.Time{}
	n.mu.Unlock()

	if previous != nil && previous != session {
		_ = previous.Close()
	}
}

func (n *agentNode) clearTunnel(session *yamux.Session) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.tunnel == session {
		n.tunnel = nil
	}
}

// closeTunnel 主动关闭当前会话，让 agent 察觉并重连。
//
// 与 clearTunnel 的区别：clearTunnel 是会话已经结束时收尾，这里是从我们这边
// 主动断。节点被删除或需要踢下线时调用，否则对端不会知道这条连接已经作废。
func (n *agentNode) closeTunnel() {
	n.mu.Lock()
	session := n.tunnel
	n.tunnel = nil
	n.mu.Unlock()

	if session != nil {
		_ = session.Close()
	}
}

func (n *agentNode) currentTunnel() *yamux.Session {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.tunnel
}

// hasTunnel 判断节点是否已经建立可用隧道。
func (n *agentNode) hasTunnel() bool {
	session := n.currentTunnel()
	return session != nil && !session.IsClosed()
}

// dialViaNode 通过节点隧道建立一条到 addr 的连接。
//
// 协议：写一行 "host:port"，agent 回一行 OK 或 ERR，之后是纯字节流。
func (s *proxyServer) dialViaNode(ctx context.Context, node *agentNode, addr string) (net.Conn, error) {
	session := node.currentTunnel()
	if session == nil || session.IsClosed() {
		return nil, fmt.Errorf("节点 %s %w", node.ID, errNoTunnel)
	}

	stream, err := session.OpenStream()
	if err != nil {
		return nil, fmt.Errorf("打开隧道流失败: %w", err)
	}

	// 让调用方的取消能传导到流上：客户端断开时及时释放 agent 侧连接。
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	}

	if _, err := fmt.Fprintf(stream, "%s\n", addr); err != nil {
		_ = stream.Close()
		return nil, err
	}

	reader := bufio.NewReader(stream)
	line, err := reader.ReadString('\n')
	if err != nil {
		_ = stream.Close()
		return nil, fmt.Errorf("等待节点确认失败: %w", err)
	}
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "OK") {
		_ = stream.Close()
		return nil, fmt.Errorf("%w: %s: %s", errNodeDial, addr, strings.TrimPrefix(line, "ERR "))
	}

	// 建立成功就不再保留握手时的 deadline，否则长连接会被提前掐断。
	_ = stream.SetDeadline(time.Time{})

	node.mu.Lock()
	node.Tasks++
	node.Inflight++
	node.LastSeen = time.Now()
	node.mu.Unlock()

	return &tunnelConn{Conn: stream, reader: reader, node: node}, nil
}

// tunnelConn 包装 yamux 流：握手时用 bufio 读过一行，剩余缓冲要接着用。
type tunnelConn struct {
	net.Conn
	reader *bufio.Reader
	node   *agentNode
	once   sync.Once
}

// Close 在关闭时把并发计数减回去。连接可能被多处置关闭，
// 用 sync.Once 保证只减一次，否则计数会漂移成负数。
func (c *tunnelConn) Close() error {
	c.once.Do(func() {
		if c.node != nil {
			c.node.mu.Lock()
			if c.node.Inflight > 0 {
				c.node.Inflight--
			}
			c.node.mu.Unlock()
		}
	})
	return c.Conn.Close()
}

func (c *tunnelConn) Read(buffer []byte) (int, error) {
	return c.reader.Read(buffer)
}

// errNodeDial 表示节点到上游的拨号失败，换一个节点可能就能通。
var errNodeDial = errors.New("节点无法连接上游")

// errNoTunnel 表示节点还在注册表里，但数据面的隧道已经断了。
//
// 必须按「这个节点不可用」处理：跳过去换下一个，或者回落直连。
// 直接把错误抛给用户的话，只要残留一条没有隧道的节点记录，
// 所有请求都会失败。
var errNoTunnel = errors.New("没有可用隧道")

// maxNodeAttempts 是一次请求最多试几个出口节点。
//
// 上限存在的意义是兜住「节点全都不可用」的情况，别把一个请求拖成串行超时。
const maxNodeAttempts = 3

// errNoExitNode 表示多出口开着、但没有可用节点，且不允许退回本机。
var errNoExitNode = errors.New("当前没有可用出口节点")

// routingTransport 按当前开关与粘性节点决定这次请求走隧道还是直连。
//
// 放在 RoundTrip 而不是构造时固定，是为了让后台的「多出口派发」开关立即生效，
// 不需要重建已有会话。
type routingTransport struct {
	owner   *proxyServer
	session *proxySession
	direct  http.RoundTripper
}

func (t *routingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.owner == nil || t.direct == nil {
		return nil, errors.New("transport 未初始化")
	}

	// 只有开启多出口、且确实有在线节点时才走隧道。
	if t.owner.multiExit.Load() && t.owner.nodes != nil {
		sessionID := ""
		if t.session != nil {
			sessionID = t.session.id
		}

		// 节点连不上上游时换一个节点重试：某个出口到校内地址不通很常见，
		// 直接把失败甩给用户没有必要。只对拨号失败重试，业务错误不重放。
		excluded := map[string]bool{}
		var lastErr error
		for attempt := 0; attempt < maxNodeAttempts; attempt++ {
			var node *agentNode
			if attempt == 0 {
				node = t.owner.nodes.Pick(sessionID)
			} else {
				node = t.owner.nodes.PickExcluding(sessionID, excluded)
			}
			if node == nil {
				break
			}
			// 节点在注册表里但隧道已经断了：记下来跳过去。
			// 这里不能 break，否则只要残留一条没有隧道的节点记录，
			// 所有请求都会被判成没有出口。
			if !node.hasTunnel() {
				lastErr = fmt.Errorf("节点 %s %w", node.ID, errNoTunnel)
				excluded[node.ID] = true
				continue
			}
			if route, ok := request.Context().Value(routeKey{}).(*routeInfo); ok {
				route.node = node.ID
			}
			response, err := t.owner.transportForNode(node).RoundTrip(request)
			if err == nil {
				return response, nil
			}
			if !errors.Is(err, errNodeDial) && !errors.Is(err, errNoTunnel) {
				return nil, err
			}
			lastErr = err
			excluded[node.ID] = true
			if errors.Is(err, errNoTunnel) {
				// 隧道在拨号前就断了，请求体没被读过，直接换下一个节点。
				continue
			}
			// 先隔离这个节点，避免同一会话的下一次请求又选中它。
			t.owner.nodes.Quarantine(node.ID, nodeQuarantineWindow)
			// 请求体只能读一次，没有 GetBody 就不能重放。
			if request.GetBody == nil && request.Body != nil && request.Body != http.NoBody {
				return nil, err
			}
			if request.GetBody != nil {
				body, bodyErr := request.GetBody()
				if bodyErr != nil {
					return nil, err
				}
				request.Body = body
			}
		}

		if lastErr != nil {
			if t.owner.failClosed.Load() {
				return nil, lastErr
			}
			return t.direct.RoundTrip(request)
		}
		// 没有可用出口时不要退回本机：那等于把 controller 的公网 IP 暴露给上游，
		// 一旦被风控冻结，所有用户一起不可用。
		if t.owner.failClosed.Load() {
			return nil, errNoExitNode
		}
	}
	return t.direct.RoundTrip(request)
}

// transportForNode 每个节点一个连接池：同一出口的 TCP 连接可以复用，
// TLS 只在 controller 与上游之间，agent 看不到明文。
func (s *proxyServer) transportForNode(node *agentNode) *http.Transport {
	if value, ok := s.nodeTransports.Load(node.ID); ok {
		return value.(*http.Transport)
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// 按 ID 重新取节点：清理程序会删除节点对象、心跳再把它重建，
			// 闭包里捕获的指针可能停在作废的那个上（隧道是 nil），
			// 于是这个连接池永远拨不通。
			current := s.nodes.get(node.ID)
			if current == nil {
				return nil, fmt.Errorf("节点 %s %w", node.ID, errNoTunnel)
			}
			return s.dialViaNode(ctx, current, addr)
		},
		TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
	}
	actual, _ := s.nodeTransports.LoadOrStore(node.ID, transport)
	return actual.(*http.Transport)
}

// closeNodeTransport 在节点删除时释放连接池。
func (s *proxyServer) closeNodeTransport(nodeID string) {
	if value, ok := s.nodeTransports.LoadAndDelete(nodeID); ok {
		value.(*http.Transport).CloseIdleConnections()
	}
}

// freezeNode 把实际承载这一跳的节点标记为降级。
//
// 不能用 Pick 反查：拨号失败会换节点重试，Pick 拿到的可能已经不是这一跳的出口。
func (s *proxyServer) freezeNode(nodeID string) {
	if s == nil || s.nodes == nil || !s.multiExit.Load() || nodeID == "" {
		return
	}
	s.nodes.Freeze(nodeID, "")
}

// applyNodeLimits 把后台设置的权重与并发上限同步到运行时节点。
//
// 节点上线时调用一次；后台改过参数后也会调用，让新值立即生效。
func (s *proxyServer) applyNodeLimits(node *agentNode) {
	if s == nil || s.nodeDir == nil || node == nil {
		return
	}
	record := s.nodeDir.Get(node.ID)
	if record == nil {
		return
	}
	// 启用状态跟着目录走：心跳回来时按后台设置恢复，禁用期间不会进调度池。
	node.setDisabled(!record.Enabled)
	node.mu.Lock()
	node.Weight = record.Weight
	node.MaxTasks = record.MaxTasks
	node.mu.Unlock()
}
