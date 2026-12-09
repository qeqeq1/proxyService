package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/hashicorp/yamux"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// 多出口（agent）模式的核心数据结构。
//
// 角色边界与旧 controller-agent 一致：凭据、CookieJar、登录状态机全部留在
// controller 这一侧；agent 只执行「一次 HTTP 请求」，不知道账号、也看不到票据。
// controller 与 agent 之间只传 method/url/headers/body 和 status/headers/body。
const (
	// agent 长轮询最多挂这么久，超过就返回一个心跳，避免中间反代超时断开。
	nodePollWait = 25 * time.Second
	// 单个任务从派发到结果的等待上限。
	nodeTaskTimeout = 40 * time.Second
	// 命中冻结页后该节点冷却多久再自动恢复。
	nodeFreezeCooldown = nodeFreezeBase
	// 超过这么久没有心跳的节点从列表里移除。
	nodeIdleTTL = 2 * time.Minute
	// 单节点同时排队 + 执行中的上限，超过就不再派给它。
	nodeMaxInflight = 16
	// 一次失败后隔离这么久，期间不再派任务；用户重试会落到别的节点。
	nodeQuarantineWindow = 30 * time.Second
	// 冻结后的首次冷却。连续冻结按倍数延长，避免在对方封禁期内反复撞。
	nodeFreezeBase = 5 * time.Minute
	// 连续冻结超过这个间隔就重新计数，说明上一次封禁已经过去了。
	nodeFreezeResetAfter = time.Hour
	// 节点队列满时最多等这么久，超过才算失败。
	nodeQueueWait = 10 * time.Second
	// controller 秒回「多出口关闭」时，agent 自己补的最小间隔。
	// 新 controller 会把请求挂满一个轮询周期，只有老 controller 才需要这一兜。
	agentIdlePollGap = 10 * time.Second
)

// agentTask 是 controller 下发给 agent 的一次请求。
//
// 不带 Cookie 字段：Cookie 由 controller 从自己的罐里取出来、拼进 Headers 的
// `Cookie` 再下发，agent 不需要理解会话，也无法在别处复用这张票。
type agentTask struct {
	ID       string            `json:"id"`
	Method   string            `json:"method"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers,omitempty"`
	BodyB64  string            `json:"bodyBase64,omitempty"`
	Follow   bool              `json:"followRedirects"`
	Deadline int64             `json:"deadlineMs,omitempty"`
}

// agentResult 是 agent 执行完一次请求后的回报。
type agentResult struct {
	ID      string              `json:"id"`
	Status  int                 `json:"status"`
	Message string              `json:"statusText,omitempty"`
	Header  map[string][]string `json:"header,omitempty"`
	BodyB64 string              `json:"bodyBase64,omitempty"`
	Error   string              `json:"error,omitempty"`
	Elapsed int64               `json:"elapsedMs"`
}

// agentNode 是一个出口节点。
type agentNode struct {
	ID       string
	Token    string
	Version  string
	PublicIP string
	Pool     string

	LastSeen   time.Time
	State      string // healthy / draining
	DrainUntil time.Time
	Freezes    int64
	// FreezeStreak 是连续冻结次数，用于指数退避；超过一小时没有新冻结会清零。
	FreezeStreak int
	lastFreezeAt time.Time
	// Disabled 来自后台的启用状态，为真时永远不参与调度。
	// 不能靠 Remove：agent 下一次心跳会把节点重新注册回来。
	Disabled bool
	Tasks    int64
	Errors   int64
	Inflight int
	// Weight 与 MaxTasks 由后台人工指定：低配设备设小权重、低上限。
	Weight   int
	MaxTasks int
	// Host 是 agent 最近一次上报的资源状况。
	Host *hostInfo

	queue   chan *agentTask
	mu      sync.Mutex
	waiting map[string]*pendingTask

	// tunnel 是这个节点当前的多路复用会话：agent 主动连上来后建立，
	// 每个上游连接是上面的一条流。断线后由 agent 重连替换。
	tunnel *yamux.Session
}

// pendingTask 跟踪一次派发：started 表示 agent 已确认收到并即将发往上游。
//
// 断线或超时时靠它判断能不能安全换节点：没 started 说明请求可能还没发出去，
// 换节点不会重复提交；已经 started 就只能按方法决定（POST 不重试）。
type pendingTask struct {
	result  chan *agentResult
	mu      sync.Mutex
	started bool
}

func (p *pendingTask) markStarted() {
	p.mu.Lock()
	p.started = true
	p.mu.Unlock()
}

func (p *pendingTask) isStarted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.started
}

func newNode(id, token string) *agentNode {
	return &agentNode{
		ID:      id,
		Token:   token,
		State:   "healthy",
		queue:   make(chan *agentTask, nodeMaxInflight),
		waiting: make(map[string]*pendingTask),
	}
}

// pickable 判断节点当前能不能接新任务：健康、冷却已过、队列没满。
func (n *agentNode) pickable(now time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Disabled {
		return false
	}
	if n.State == "draining" && now.After(n.DrainUntil) {
		n.State = "healthy"
	}
	return n.State == "healthy" && len(n.queue) < cap(n.queue)
}

// isDisabled 读取禁用状态。
func (n *agentNode) isDisabled() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.Disabled
}

// setDisabled 切换后台的启用状态。禁用只影响调度，隧道保留，重新启用立刻可用。
func (n *agentNode) setDisabled(disabled bool) {
	n.mu.Lock()
	n.Disabled = disabled
	n.mu.Unlock()
}

func (n *agentNode) touch(version, ip string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.LastSeen = time.Now()
	if version != "" {
		n.Version = version
	}
	if ip != "" {
		n.PublicIP = ip
	}
}

// execute 把任务放进节点队列，等 agent 回报。
func (n *agentNode) execute(ctx context.Context, task *agentTask) (*agentResult, bool, error) {
	ch := make(chan *agentResult, 1)
	pending := &pendingTask{result: ch}

	n.mu.Lock()
	if len(n.queue) >= cap(n.queue) {
		n.mu.Unlock()
		return nil, false, errors.New("该出口节点繁忙")
	}
	n.waiting[task.ID] = pending
	n.Inflight++
	n.Tasks++
	n.mu.Unlock()

	defer func() {
		n.mu.Lock()
		delete(n.waiting, task.ID)
		if n.Inflight > 0 {
			n.Inflight--
		}
		n.mu.Unlock()
	}()

	// 队列满时阻塞等空位，而不是立刻判繁忙。
	select {
	case n.queue <- task:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case <-time.After(nodeQueueWait):
		return nil, false, errors.New("出口节点排队已满")
	}

	timer := time.NewTimer(nodeTaskTimeout)
	defer timer.Stop()

	select {
	case result := <-ch:
		if result.Error != "" {
			n.mu.Lock()
			n.Errors++
			n.mu.Unlock()
			return nil, pending.isStarted(), errors.New(result.Error)
		}
		return result, true, nil
	case <-ctx.Done():
		return nil, pending.isStarted(), ctx.Err()
	case <-timer.C:
		n.mu.Lock()
		n.Errors++
		n.mu.Unlock()
		return nil, pending.isStarted(), errors.New("出口节点执行超时")
	}
}

func (n *agentNode) deliver(result *agentResult) bool {
	n.mu.Lock()
	pending, ok := n.waiting[result.ID]
	n.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case pending.result <- result:
	default:
	}
	return true
}

// deliverStarted 记录「这个任务已经被 agent 接走、即将发往上游」。
func (n *agentNode) deliverStarted(id string) bool {
	n.mu.Lock()
	pending, ok := n.waiting[id]
	n.mu.Unlock()
	if !ok {
		return false
	}
	pending.markStarted()
	return true
}

// freeze 把节点标记为降级：冻结页说明该出口的 IP 已经被上游拉黑，
// 继续派任务只会继续吃冻结页，冷却一段时间再放回来。
func (n *agentNode) freeze(now time.Time, ip string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	// 距离上次冻结太久，说明封禁期已过，重新从最短冷却开始。
	if n.lastFreezeAt.IsZero() || now.Sub(n.lastFreezeAt) > nodeFreezeResetAfter {
		n.FreezeStreak = 0
	}
	n.FreezeStreak++
	n.lastFreezeAt = now
	n.Freezes++

	n.State = "draining"
	n.DrainUntil = now.Add(freezeBackoff(n.FreezeStreak))
	if ip != "" {
		n.PublicIP = ip
	}
}

// freezeBackoff 返回第 streak 次连续冻结的冷却时长：5 分钟起，每次翻倍，上限 2 小时。
func freezeBackoff(streak int) time.Duration {
	if streak <= 1 {
		return nodeFreezeBase
	}
	cooldown := nodeFreezeBase << (streak - 1)
	if cooldown > 2*time.Hour {
		cooldown = 2 * time.Hour
	}
	return cooldown
}

// nodeRegistry 管所有出口节点，以及「会话 -> 节点」的粘性绑定。
type nodeRegistry struct {
	mu     sync.RWMutex
	nodes  map[string]*agentNode
	sticky map[string]string
}

func newNodeRegistry() *nodeRegistry {
	return &nodeRegistry{
		nodes:  make(map[string]*agentNode),
		sticky: make(map[string]string),
	}
}

// Register 处理 agent 注册与心跳。token 必须匹配已有节点，新节点必须带 token。
func (r *nodeRegistry) Register(id, token, version, ip string) (*agentNode, error) {
	if id == "" || token == "" {
		return nil, errors.New("节点 ID 和 token 都不能为空")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	node, ok := r.nodes[id]
	if !ok {
		node = newNode(id, token)
		r.nodes[id] = node
	} else if node.Token != token {
		return nil, errors.New("节点 token 不匹配")
	}

	node.touch(version, ip)
	return node, nil
}

func (r *nodeRegistry) get(id string) *agentNode {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.nodes[id]
}

// Bind 把会话固定到某个节点：同一会话的后续请求必须走同一出口，
// 上游看到的 IP、TLS 会话才保持一致。
func (r *nodeRegistry) Bind(sessionID, nodeID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sticky[sessionID] = nodeID
}

// Pick 给会话挑一个节点：粘性优先，否则选当前排队最少的健康节点。
func (r *nodeRegistry) Pick(sessionID string) *agentNode {
	now := time.Now()

	r.mu.RLock()
	stickyID := r.sticky[sessionID]
	nodes := make([]*agentNode, 0, len(r.nodes))
	for _, node := range r.nodes {
		nodes = append(nodes, node)
	}
	r.mu.RUnlock()

	if stickyID != "" {
		for _, node := range nodes {
			if node.ID == stickyID && node.pickable(now) && node.hasCapacity() {
				return node
			}
		}
	}

	// 按「当前并发 / 权重」选最小：权重高的节点在同样并发下得分更低，先被选中，
	// 长期看承载的并发与权重成正比。超过 MaxTasks 的节点直接跳过。
	var best *agentNode
	bestScore := 0.0
	for _, node := range nodes {
		if !node.pickable(now) || !node.hasCapacity() {
			continue
		}
		score := float64(node.inflightCount()) / float64(node.weightValue())
		if best == nil || score < bestScore {
			best, bestScore = node, score
		}
	}
	if best != nil {
		return best
	}

	// 全部被隔离或队列已满：退回最早结束隔离的那个，保证还有一条路可走。
	var fallback *agentNode
	for _, node := range nodes {
		if node.isDisabled() {
			continue
		}
		if fallback == nil || node.DrainUntil.Before(fallback.DrainUntil) {
			fallback = node
		}
	}
	return fallback
}

// PickExcluding 与 Pick 相同，但跳过已经试过的节点，且不做粘性绑定。
//
// 重试必须换节点：粘性会把请求又送回刚失败的那台。
func (r *nodeRegistry) PickExcluding(sessionID string, exclude map[string]bool) *agentNode {
	now := time.Now()

	r.mu.RLock()
	nodes := make([]*agentNode, 0, len(r.nodes))
	for _, node := range r.nodes {
		nodes = append(nodes, node)
	}
	r.mu.RUnlock()

	var best *agentNode
	for _, node := range nodes {
		if exclude[node.ID] || !node.pickable(now) {
			continue
		}
		if best == nil || len(node.queue) < len(best.queue) {
			best = node
		}
	}
	return best
}

// Quarantine 把节点短暂隔离：一次执行失败后，别让后续请求继续撞同一个出口。
//
// 与 freeze 的区别：freeze 是上游明确返回冻结页，隔离更久；这里只是执行失败，
// 短时间避开即可，不计入冻结次数。
func (r *nodeRegistry) Quarantine(nodeID string, window time.Duration) {
	now := time.Now()

	// 只有存在其它可用节点时才隔离。单节点部署时隔离等于停服，
	// 下次请求该撞上还是得撞，不如直接放行。
	r.mu.RLock()
	others := 0
	for id, candidate := range r.nodes {
		if id != nodeID && candidate.pickable(now) {
			others++
		}
	}
	node := r.nodes[nodeID]
	r.mu.RUnlock()

	if node == nil || others == 0 {
		return
	}
	node.mu.Lock()
	defer node.mu.Unlock()
	if until := now.Add(window); until.After(node.DrainUntil) {
		node.DrainUntil = until
	}
	if node.State != "draining" {
		node.State = "draining"
	}
}

// Freeze 记录一次冻结并让节点进入冷却。
func (r *nodeRegistry) Freeze(nodeID, ip string) {
	if node := r.get(nodeID); node != nil {
		node.freeze(time.Now(), ip)
	}
}

// UnbindNode 在节点被移除时清掉所有指向它的粘性关系，避免会话永远找不到出口。
func (r *nodeRegistry) UnbindNode(nodeID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for session, node := range r.sticky {
		if node == nodeID {
			delete(r.sticky, session)
		}
	}
}

// Remove 立即移除一个节点并清掉指向它的粘性关系。
//
// 必须连隧道一起关掉。只把节点对象从表里删掉、留着会话不动的话，agent 那边
// 连接好好的，它不会重连；controller 这边节点已经没了，这条隧道永远不会再被
// 使用，直到进程重启或 agent 自己因为别的原因断线。
func (r *nodeRegistry) Remove(nodeID string) {
	r.mu.Lock()
	node := r.nodes[nodeID]
	delete(r.nodes, nodeID)
	for session, id := range r.sticky {
		if id == nodeID {
			delete(r.sticky, session)
		}
	}
	r.mu.Unlock()

	// 关闭放在锁外：Close 会让 serveTunnel 返回，那条路径要拿 node.mu，
	// 在这里持着 r.mu 等它会多一层没必要的等待。
	if node != nil {
		node.closeTunnel()
	}
}

// Cleanup 移除长时间没心跳的节点。
func (r *nodeRegistry) Cleanup(now time.Time) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var removed []string
	for id, node := range r.nodes {
		node.mu.Lock()
		// 有活隧道就说明 agent 还在线。LastSeen 只在心跳和实际派发时更新，
		// 一台没流量的节点会被判成失联；这时删掉节点对象会把它正在用的
		// 隧道一起孤立——agent 那边不报错，于是永远不会重连。
		liveTunnel := node.tunnel != nil && !node.tunnel.IsClosed()
		stale := now.Sub(node.LastSeen) > nodeIdleTTL && !liveTunnel
		node.mu.Unlock()
		if stale {
			delete(r.nodes, id)
			removed = append(removed, id)
		}
	}
	for _, id := range removed {
		for session, node := range r.sticky {
			if node == id {
				delete(r.sticky, session)
			}
		}
	}
	return removed
}

// nodeInfo 是后台展示用的快照。
type nodeInfo struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	PublicIP string `json:"publicIp,omitempty"`
	Version  string `json:"version,omitempty"`
	Pool     string `json:"pool,omitempty"`
	Freezes  int64  `json:"freezes"`
	Tasks    int64  `json:"tasks"`
	Errors   int64  `json:"errors"`
	Inflight int    `json:"inflight"`
	// Tunnel 表示该节点是否已建立多路复用隧道；没有隧道的节点不会被派发。
	Tunnel     bool      `json:"tunnel"`
	Weight     int       `json:"weight"`
	MaxTasks   int       `json:"maxTasks"`
	Host       *hostInfo `json:"host,omitempty"`
	LastSeen   string    `json:"lastSeen"`
	DrainUntil string    `json:"drainUntil,omitempty"`
}

func (r *nodeRegistry) Snapshot() []nodeInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()

	now := time.Now()
	items := make([]nodeInfo, 0, len(r.nodes))
	for _, node := range r.nodes {
		node.mu.Lock()
		state := node.State
		if state == "draining" && now.After(node.DrainUntil) {
			state = "healthy"
		}
		items = append(items, nodeInfo{
			ID:         node.ID,
			State:      state,
			PublicIP:   node.PublicIP,
			Version:    node.Version,
			Pool:       node.Pool,
			Freezes:    node.Freezes,
			Tasks:      node.Tasks,
			Errors:     node.Errors,
			Inflight:   node.Inflight,
			Tunnel:     node.tunnel != nil && !node.tunnel.IsClosed(),
			Weight:     node.Weight,
			MaxTasks:   node.MaxTasks,
			Host:       node.Host,
			LastSeen:   node.LastSeen.Format("15:04:05"),
			DrainUntil: drainLabel(node, state, now),
		})
		node.mu.Unlock()
	}
	sort.Slice(items, func(a, b int) bool { return items[a].ID < items[b].ID })
	return items
}

func drainLabel(node *agentNode, state string, now time.Time) string {
	if state != "draining" {
		return ""
	}
	left := node.DrainUntil.Sub(now)
	if left <= 0 {
		return ""
	}
	return left.Truncate(time.Second).String()
}

// ---------------------------------------------------------------------------
// controller 侧：把一次请求交给节点执行
// ---------------------------------------------------------------------------

// executeOnAnyNode 选一个节点执行一次，失败就返回错误。
//
// 不在同一次请求内自动重试：重试会掩盖 cookie 已经失效的事实，还可能把登录表单
// 重复提交。失败节点会被短暂隔离，用户下次点重试时自然落到别的 agent。
func (s *proxyServer) executeOnAnyNode(ctx context.Context, sessionID, method, targetURL string, headers map[string]string, body []byte) (*agentResult, *agentNode, error) {
	node := s.nodes.Pick(sessionID)
	if node == nil {
		return nil, nil, errors.New("没有可用的出口节点")
	}

	// 节点限流：保护单个出口，超出速率就排队，不丢弃。
	nodeRate := 0.0
	if s.nodeDir != nil {
		if record := s.nodeDir.Get(node.ID); record != nil && record.RateLimit > 0 {
			nodeRate = float64(record.RateLimit)
		}
	}
	if err := s.nodeLimiter.Wait(ctx, node.ID, nodeRate, 0); err != nil {
		return nil, node, err
	}

	task := &agentTask{
		ID:      randomID(),
		Method:  method,
		URL:     targetURL,
		Headers: headers,
		Follow:  false, // 逐跳由 controller 控制，agent 永远不跟随
	}
	if len(body) > 0 {
		task.BodyB64 = base64.StdEncoding.EncodeToString(body)
	}

	result, _, err := node.execute(ctx, task)
	if err != nil {
		// 先隔离这台，别让下一个请求又撞上来。
		s.nodes.Quarantine(node.ID, nodeQuarantineWindow)
		return nil, node, err
	}
	return result, node, nil
}

// sendViaNode 与 proxySession.send 做同一件事，区别是最终那一跳由 agent 执行。
//
// 重定向由 controller 逐跳处理：每一跳都要把 agent 回传的 Set-Cookie 写回本地罐，
// 否则 CAS 登录链上的中间票据会丢，登录会直接失败。
func (s *proxyServer) sendViaNode(ctx context.Context, session *proxySession, method string, targetURL *url.URL, headers map[string]string, bodyBytes []byte, followRedirects bool) (*upstreamResponse, error) {
	current := targetURL
	body := bodyBytes

	for hop := 0; hop <= maxRedirects; hop++ {
		if err := s.currentPolicy().checkTarget(current); err != nil {
			return nil, err
		}

		reqHeaders := make(map[string]string, len(headers)+1)
		for key, value := range headers {
			// Cookie 由 controller 统一附加，agent 不允许自己带。
			if strings.EqualFold(key, "Host") || strings.EqualFold(key, "Cookie") {
				continue
			}
			reqHeaders[key] = value
		}
		if cookieHeader := sessionCookieHeader(session.jar, current); cookieHeader != "" {
			reqHeaders["Cookie"] = cookieHeader
		}

		result, node, err := s.executeOnAnyNode(ctx, session.id, method, current.String(), reqHeaders, body)
		if err != nil {
			return nil, err
		}

		header := make(http.Header, len(result.Header))
		for key, values := range result.Header {
			header[key] = append([]string(nil), values...)
		}
		session.jar.setFromHeader(current, header["Set-Cookie"])

		// 命中冻结页：立即让这个出口降级，并把这次请求按阻塞错误上报，
		// 让后台和客户端都能看到「换出口重试」而不是继续吃 200 的空页面。
		if detectFrozenPage(bodyOf(result)) {
			s.nodes.Freeze(node.ID, "")
			s.recordFreeze(session, current.String(), node.ID, result.Status, bodyOf(result))
			return nil, errors.New("上游返回冻结页，该出口已降级")
		}

		if followRedirects && isRedirectStatus(result.Status) {
			location := header.Get("Location")
			if location != "" {
				next, err := current.Parse(location)
				if err != nil {
					return nil, err
				}
				if err := s.currentPolicy().checkTarget(next); err != nil {
					return nil, err
				}
				// 303 一律改 GET，其余保留原方法。
				if result.Status == http.StatusSeeOther {
					method, body = http.MethodGet, nil
				}
				current = next
				continue
			}
		}

		decoded, err := base64.StdEncoding.DecodeString(result.BodyB64)
		if err != nil {
			return nil, fmt.Errorf("出口返回的响应体无法解码: %w", err)
		}
		statusText := result.Message
		if statusText == "" {
			statusText = fmt.Sprintf("%d %s", result.Status, http.StatusText(result.Status))
		}
		return &upstreamResponse{
			StatusCode: result.Status,
			Status:     statusText,
			Header:     header,
			Body:       decoded,
		}, nil
	}

	return nil, fmt.Errorf("stopped after %d redirects", maxRedirects)
}

func bodyOf(result *agentResult) []byte {
	if result.BodyB64 == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(result.BodyB64)
	if err != nil {
		return nil
	}
	return decoded
}

func isRedirectStatus(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// sessionCookieHeader 把罐里属于 target 的 cookie 拼成请求头。
func sessionCookieHeader(jar *trackingJar, target *url.URL) string {
	cookies := jar.cookiesFor(target)
	if len(cookies) == 0 {
		return ""
	}
	var builder strings.Builder
	for index, cookie := range cookies {
		if index > 0 {
			builder.WriteString("; ")
		}
		builder.WriteString(cookie.Name)
		builder.WriteString("=")
		builder.WriteString(cookie.Value)
	}
	return builder.String()
}

// randomID 生成任务 ID。
func randomID() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

// weightValue 返回有效权重，未设置时按 100 处理。
func (n *agentNode) weightValue() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Weight <= 0 {
		return 100
	}
	return n.Weight
}

func (n *agentNode) inflightCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.Inflight
}

// hasCapacity 判断是否还能接新任务：MaxTasks 为 0 表示不限。
func (n *agentNode) hasCapacity() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.MaxTasks <= 0 || n.Inflight < n.MaxTasks
}
