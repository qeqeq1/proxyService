package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// agentConfig 是 agent 进程的配置。
type agentConfig struct {
	ControllerURL string
	NodeID        string
	Token         string
	Version       string
	// StatusAddr 为空表示不提供本地状态端点。
	StatusAddr  string
	StatusToken string

	// UpdatePolicy 决定这次升级能不能装：公钥、下载 host 白名单、是否允许降级。
	UpdatePolicy updatePolicy

	// mTLS：agent 连 controller 时出示的客户端证书与信任的 CA。
	TLSCert string
	TLSKey  string
	TLSCA   string
}

// agentPollRequest 是 agent 领任务时提交的身份信息。
type agentPollRequest struct {
	NodeID  string `json:"nodeId"`
	Token   string `json:"token"`
	Version string `json:"version,omitempty"`
	// Host 是 agent 自身的资源状况，controller 存下来供后台展示与人工调权重。
	Host *hostInfo `json:"host,omitempty"`
}

// agentUpdate 是 controller 下发的升级指令。
//
// 必须带 sha256：agent 只信任内容校验通过的二进制，不校验就不落地。
type agentUpdate struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature,omitempty"`
	Mandatory bool   `json:"mandatory,omitempty"`
}

// agentPollResponse 是 controller 的回复：任务、心跳、升级指令三者之一。
type agentPollResponse struct {
	// Disabled 表示 controller 当前不派发任务，agent 收到后按心跳处理即可。
	Disabled  bool         `json:"disabled,omitempty"`
	Heartbeat bool         `json:"heartbeat,omitempty"`
	Task      *agentTask   `json:"task,omitempty"`
	Update    *agentUpdate `json:"update,omitempty"`
	Error     string       `json:"error,omitempty"`
}

// agentRuntime 是 agent 本地状态端点的数据来源。
type agentRuntime struct {
	mu sync.RWMutex

	NodeID     string
	Controller string
	Version    string

	Connected bool
	// Tunnel 表示数据面隧道是否已建立；与 Connected（控制面轮询）分开。
	Tunnel       bool
	LastError    string
	LastPollAt   time.Time
	LastTaskAt   time.Time
	StartedAt    time.Time
	UpdateState  string
	UpdateDetail string

	Tasks    atomic.Int64
	Failures atomic.Int64
}

func newAgentRuntime(cfg agentConfig) *agentRuntime {
	return &agentRuntime{
		NodeID:     cfg.NodeID,
		Controller: cfg.ControllerURL,
		Version:    cfg.Version,
		StartedAt:  time.Now(),
	}
}

func (r *agentRuntime) setError(message string) {
	r.mu.Lock()
	r.LastError = message
	r.mu.Unlock()
}

func (r *agentRuntime) setTunnel(up bool) {
	r.mu.Lock()
	r.Tunnel = up
	r.mu.Unlock()
}

func (r *agentRuntime) notePoll() {
	r.mu.Lock()
	r.Connected = true
	r.LastPollAt = time.Now()
	r.mu.Unlock()
}

func (r *agentRuntime) noteTask() {
	r.mu.Lock()
	r.LastTaskAt = time.Now()
	r.mu.Unlock()
}

func (r *agentRuntime) snapshot() map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()

	state := map[string]any{
		"nodeId":     r.NodeID,
		"controller": r.Controller,
		"version":    r.Version,
		"connected":  r.Connected,
		// connected 只表示控制面心跳；数据面通不通看 tunnel。
		"tunnel":    r.Tunnel,
		"uptime":    time.Since(r.StartedAt).Truncate(time.Second).String(),
		"tasks":     r.Tasks.Load(),
		"failures":  r.Failures.Load(),
		"lastError": r.LastError,
	}
	if !r.LastPollAt.IsZero() {
		state["lastPollAgo"] = time.Since(r.LastPollAt).Truncate(time.Second).String()
	}
	if !r.LastTaskAt.IsZero() {
		state["lastTaskAgo"] = time.Since(r.LastTaskAt).Truncate(time.Second).String()
	}
	if r.UpdateState != "" {
		state["update"] = map[string]string{
			"state":  r.UpdateState,
			"detail": r.UpdateDetail,
		}
	}
	return state
}

// handleAgentPoll 是 agent 长轮询的入口，同时承担注册与升级下发。
func (s *proxyServer) handleAgentPoll(w http.ResponseWriter, r *http.Request) {
	if s.nodes == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var request agentPollRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}

	if err := s.authenticateNode(request.NodeID, request.Token); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}

	node, err := s.nodes.Register(request.NodeID, request.Token, request.Version, s.requestIP(r))
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	// 每次心跳都同步一次后台设置的权重与并发上限，改完立即生效。
	s.applyNodeLimits(node)
	if request.Host != nil {
		request.Host.UpdatedAt = time.Now().Format("15:04:05")
		node.mu.Lock()
		node.Host = request.Host
		node.mu.Unlock()
	}

	// 版本不一致就下发升级指令。没有配置目标版本时什么都不做。
	arch := ""
	if request.Host != nil {
		arch = request.Host.Arch
	}
	if update := s.agentUpdateFor(request.Version, arch); update != nil {
		writeJSON(w, http.StatusOK, agentPollResponse{Update: update})
		return
	}

	// 多出口开关关闭时节点照常上线（后台能看到它），但不领任务。
	// 这样开关可以在后台随时打开，agent 不需要重启或重新注册。
	//
	// 不能立刻返回：agent 收到响应就马上再发一次，立刻返回等于让所有节点空转。
	// 实测这种做法下单节点每分钟 1400 到 2500 次心跳，是正常值的数百倍，
	// nginx 访问日志十几天涨到 629 MB。挂住一个轮询周期再回，
	// 频率与正常心跳一致；开关打开后最多等一个周期就能领到任务。
	timer := time.NewTimer(s.pollWaitFor())
	defer timer.Stop()

	if !s.multiExit.Load() {
		select {
		case <-timer.C:
			writeJSON(w, http.StatusOK, agentPollResponse{Heartbeat: true, Disabled: true})
		case <-r.Context().Done():
		}
		return
	}

	select {
	case task := <-node.queue:
		writeJSON(w, http.StatusOK, agentPollResponse{Task: task})
	case <-timer.C:
		writeJSON(w, http.StatusOK, agentPollResponse{Heartbeat: true})
	case <-r.Context().Done():
	}
}

// pollWaitFor 返回长轮询挂起的时长。测试里把它调小，避免每条用例等 25 秒。
func (s *proxyServer) pollWaitFor() time.Duration {
	if s.pollWait > 0 {
		return s.pollWait
	}
	return nodePollWait
}

// agentUpdateFor 在 agent 版本与 controller 期望不一致时返回升级指令。
//
// 有发布目录时按节点架构选包：arm64 节点只拿 arm64 的产物，
// 没上报架构的旧 agent 一律不推，避免装错平台。
func (s *proxyServer) agentUpdateFor(agentVersion, arch string) *agentUpdate {
	s.artifactMu.RLock()
	defer s.artifactMu.RUnlock()

	target := s.agentTargetVersion
	if target == "" {
		target = s.agentAssetsVersion
	}
	if target == "" || agentVersion == target {
		return nil
	}

	if len(s.agentAssets) > 0 {
		if arch == "" {
			return nil
		}
		asset, ok := s.agentAssets["njust-proxy-linux-"+arch]
		if !ok {
			return nil
		}
		return &agentUpdate{
			Version:   target,
			URL:       "/__agent__/artifact?arch=" + url.QueryEscape(arch),
			SHA256:    asset.SHA256,
			Signature: asset.Signature,
		}
	}

	// 包地址：显式配置优先；没配但托管了本地包时，默认从 controller 下载。
	url := s.agentUpdateURL
	if url == "" && s.artifactPath != "" {
		url = "/__agent__/artifact"
	}
	if url == "" {
		return nil
	}

	// 摘要：托管包时由 controller 启动时算好，省掉人工填写。
	sha := s.agentUpdateSHA
	if sha == "" && s.artifactPath != "" {
		sha = s.artifactHash
	}

	// 没有签名就不下发：宁可让节点停在旧版本，也不推一个无法验证来源的包。
	if sha == "" || s.agentUpdateSig == "" {
		return nil
	}

	return &agentUpdate{
		Version:   s.agentTargetVersion,
		URL:       url,
		SHA256:    sha,
		Signature: s.agentUpdateSig,
	}
}

// handleAgentResult 接收 agent 执行完的回报。
func (s *proxyServer) handleAgentResult(w http.ResponseWriter, r *http.Request) {
	if s.nodes == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var request struct {
		NodeID string `json:"nodeId"`
		Token  string `json:"token"`
		agentResult
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}
	if err := s.authenticateNode(request.NodeID, request.Token); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}

	node := s.nodes.get(request.NodeID)
	if node == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "节点未注册"})
		return
	}
	node.touch("", "")

	if !node.deliver(&request.agentResult) {
		writeJSON(w, http.StatusOK, map[string]string{"ok": "ignored"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
}

// runAgentLoop 是 agent 进程的主循环：领任务、执行、回报，顺带处理升级。
func runAgentLoop(ctx context.Context, cfg agentConfig, runtime *agentRuntime, logger *log.Logger) error {
	if cfg.ControllerURL == "" || cfg.NodeID == "" || cfg.Token == "" {
		return errors.New("agent 模式必须同时提供 controller 地址、节点 ID 和 token")
	}

	pollClient, err := buildAgentClient(cfg)
	if err != nil {
		return err
	}
	if cfg.StatusAddr != "" {
		go serveAgentStatus(ctx, cfg, runtime, logger)
	}

	// 数据面：一条持久隧道承载所有上游连接。
	go runAgentTunnel(ctx, cfg, runtime, logger)

	logger.Printf("agent %s 已启动，controller=%s", cfg.NodeID, parseNodeURL(cfg.ControllerURL))
	backoff := time.Second

	for ctx.Err() == nil {
		pollStarted := time.Now()
		response, err := pollTask(ctx, pollClient, cfg)
		if err != nil {
			runtime.mu.Lock()
			runtime.Connected = false
			runtime.mu.Unlock()
			runtime.setError(err.Error())
			logger.Printf("领取任务失败：%v", err)
			sleepContext(ctx, backoff)
			if backoff < 15*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		runtime.notePoll()

		if response.Update != nil {
			// 升级期间不再领任务：替换二进制后进程会退出，由 systemd 拉起。
			if err := applyAgentUpdate(*response.Update, cfg, runtime, logger); err != nil {
				logger.Printf("升级失败：%v", err)
				runtime.Failures.Add(1)
				runtime.setError("升级失败：" + err.Error())
				sleepContext(ctx, 30*time.Second)
			}
			continue
		}

		// 隧道模式下 poll 只做心跳与升级指令，不再承载任务。
		// 旧的 Task 分支保留为空，避免历史 controller 下发任务时 panic。
		//
		// controller 回「多出口关闭」却秒回，说明它没把请求挂住。这时不补间隔
		// 就是忙轮询，单节点每分钟能打到两千多次。新 controller 会挂满一个
		// 轮询周期，只有老版本需要这一兜。
		if response.Disabled && time.Since(pollStarted) < time.Second {
			sleepContext(ctx, agentIdlePollGap)
		}
	}
	return ctx.Err()
}

func pollTask(ctx context.Context, client *http.Client, cfg agentConfig) (*agentPollResponse, error) {
	payload, err := json.Marshal(agentPollRequest{
		NodeID:  cfg.NodeID,
		Token:   cfg.Token,
		Version: cfg.Version,
		Host:    collectHostInfo(),
	})
	if err != nil {
		return nil, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.ControllerURL, "/")+"/__agent__/poll", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("controller 返回 %d：%s", response.StatusCode, strings.TrimSpace(string(message)))
	}

	var decoded agentPollResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	if decoded.Error != "" {
		return nil, errors.New(decoded.Error)
	}
	return &decoded, nil
}

func reportResult(ctx context.Context, client *http.Client, cfg agentConfig, result *agentResult) error {
	payload, err := json.Marshal(struct {
		NodeID string `json:"nodeId"`
		Token  string `json:"token"`
		*agentResult
	}{NodeID: cfg.NodeID, Token: cfg.Token, agentResult: result})
	if err != nil {
		return err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.ControllerURL, "/")+"/__agent__/result", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	return nil
}

func executeAgentTask(client *http.Client, task *agentTask) *agentResult {
	started := time.Now()
	result := &agentResult{ID: task.ID}

	body, err := base64.StdEncoding.DecodeString(task.BodyB64)
	if err != nil {
		result.Error = "请求体无法解码"
		return result
	}

	request, err := http.NewRequest(task.Method, task.URL, bytes.NewReader(body))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	for key, value := range task.Headers {
		request.Header.Set(key, value)
	}

	response, err := client.Do(request)
	if err != nil {
		result.Error = err.Error()
		result.Elapsed = time.Since(started).Milliseconds()
		return result
	}
	defer response.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		result.Error = err.Error()
		result.Elapsed = time.Since(started).Milliseconds()
		return result
	}

	result.Status = response.StatusCode
	result.Message = response.Status
	result.Header = make(map[string][]string, len(response.Header))
	for key, values := range response.Header {
		result.Header[key] = append([]string(nil), values...)
	}
	result.BodyB64 = base64.StdEncoding.EncodeToString(responseBody)
	result.Elapsed = time.Since(started).Milliseconds()
	return result
}

// applyAgentUpdate 校验并安装升级包，然后退出让 systemd 拉起。
//
// 顺序固定：版本检查 -> 下载（HTTPS + host 白名单）-> sha256 -> Ed25519 验签 ->
// 落盘替换。任何一步失败都保留旧二进制继续服务。
func applyAgentUpdate(update agentUpdate, cfg agentConfig, runtime *agentRuntime, logger *log.Logger) error {
	if !cfg.UpdatePolicy.AllowDowngrade && compareVersions(update.Version, cfg.Version) <= 0 {
		return fmt.Errorf("拒绝升级：目标版本 %s 不高于当前 %s", update.Version, cfg.Version)
	}

	runtime.mu.Lock()
	runtime.UpdateState = "downloading"
	runtime.UpdateDetail = update.Version
	runtime.mu.Unlock()

	content, err := downloadVerified(update, cfg.UpdatePolicy, cfg.ControllerURL, cfg.NodeID, cfg.Token)
	if err != nil {
		return err
	}

	executable, err := os.Executable()
	if err != nil {
		return err
	}

	runtime.mu.Lock()
	runtime.UpdateState = "replacing"
	runtime.mu.Unlock()

	if err := installUpdate(content, executable); err != nil {
		return err
	}

	logger.Printf("已升级到 %s，退出等待 systemd 拉起", update.Version)
	runtime.mu.Lock()
	runtime.UpdateState = "restarting"
	runtime.mu.Unlock()
	os.Exit(3)
	return nil
}

// serveAgentStatus 提供本机只读状态：
//
//	GET /status   JSON 快照
//	GET /health   200 ok
//
// 默认只监听回环；如果配置成对外地址又没给 token，直接拒绝启动，避免把
// 节点信息裸奔到公网。
func serveAgentStatus(ctx context.Context, cfg agentConfig, runtime *agentRuntime, logger *log.Logger) {
	address := cfg.StatusAddr
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		logger.Printf("状态端点地址无效：%v", err)
		return
	}
	if !isLoopbackHost(host) && cfg.StatusToken == "" {
		logger.Printf("拒绝在 %s 上启动状态端点：非回环地址必须配置 --agent-status-token", address)
		return
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nodeId": runtime.NodeID})
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if cfg.StatusToken != "" {
			header := r.Header.Get("Authorization")
			if header != "Bearer "+cfg.StatusToken {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "需要 agent 状态令牌"})
				return
			}
		}
		writeJSON(w, http.StatusOK, runtime.snapshot())
	})

	server := &http.Server{Addr: address, Handler: mux}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	logger.Printf("agent 状态端点：http://%s/status", address)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Printf("状态端点退出：%v", err)
	}
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func sleepContext(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// requestIP 取调用方地址。
//
// 不能只读 RemoteAddr：controller 前面有一层 nginx，agent 的 poll 与隧道请求
// 到这里时 RemoteAddr 恒为 127.0.0.1，节点表里所有节点的出口 IP 都会显示成
// 回环地址，后台登录的失败计数也会把所有人算成同一个来源。统一走 clientIP，
// 与请求日志用同一套 trustProxyHeaders 判定。
func (s *proxyServer) requestIP(r *http.Request) string {
	if s == nil {
		return clientIP(r, false)
	}
	return clientIP(r, s.trustProxyHeaders.Load())
}

// parseNodeURL 只用于日志里显示，避免把 token 打进日志。
func parseNodeURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return parsed.Host
}

// buildAgentClient 构造访问 controller 的 HTTP 客户端。
//
// 配了客户端证书就走 mTLS：controller 侧的 nginx 用 ssl_verify_client 校验，
// 没证书的请求在 TLS 握手阶段就会被拒绝，比 token 更早挡住。
func buildAgentClient(cfg agentConfig) (*http.Client, error) {
	client := &http.Client{Timeout: nodePollWait + 10*time.Second}
	if cfg.TLSCert == "" {
		return client, nil
	}

	certificate, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
	if err != nil {
		return nil, fmt.Errorf("加载客户端证书失败: %w", err)
	}
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{certificate},
		MinVersion:   tls.VersionTLS12,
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
		tlsConfig.RootCAs = pool
	}

	client.Transport = &http.Transport{TLSClientConfig: tlsConfig}
	return client, nil
}

// handleAgentStarted 记录「这个任务已经被 agent 接走、即将发往上游」。
//
// controller 靠它区分「还没发出去」和「可能已经到达上游」：前者可以安全换节点重试，
// 后者只能按请求方法决定，避免重复提交登录表单。
func (s *proxyServer) handleAgentStarted(w http.ResponseWriter, r *http.Request) {
	if s.nodes == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var request struct {
		NodeID string `json:"nodeId"`
		Token  string `json:"token"`
		ID     string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}
	if err := s.authenticateNode(request.NodeID, request.Token); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}

	node := s.nodes.get(request.NodeID)
	if node == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "节点未注册"})
		return
	}
	node.touch("", "")
	if !node.deliverStarted(request.ID) {
		writeJSON(w, http.StatusOK, map[string]string{"ok": "ignored"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
}

// reportStarted 通知 controller：这个任务即将发往上游。
//
// 上报失败只记日志、继续执行：POST 到达 controller 的概率高，若因此放弃执行，
// 反而会让一个已经生效的任务悬空到超时。
func reportStarted(ctx context.Context, client *http.Client, cfg agentConfig, taskID string) error {
	payload, err := json.Marshal(map[string]string{
		"nodeId": cfg.NodeID,
		"token":  cfg.Token,
		"id":     taskID,
	})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.ControllerURL, "/")+"/__agent__/started", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	io.Copy(io.Discard, io.LimitReader(response.Body, 2048))
	return nil
}
