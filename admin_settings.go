package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 运行设置：存放在配置库的 settings 表，后台改完即时生效，不用重启。
//
// 只放"运行时改变有意义"的值。监听地址、加密密钥这类必须在启动时确定的，
// 仍然留在命令行/env 里。
type settingsPayload struct {
	PublicURL string `json:"publicUrl"`
	// 运行时可调的限速与安全开关，保存后下一请求即生效。
	RateLimit        int  `json:"rateLimit"`
	MaxInFlight      int  `json:"maxInFlight"`
	AccountRate      int  `json:"accountRate"`
	AccountBurst     int  `json:"accountBurst"`
	NodeRate         int  `json:"nodeRate"`
	NodeBurst        int  `json:"nodeBurst"`
	QueueMaxWaitMS   int  `json:"queueMaxWaitMs"`
	TrustProxyHeader bool `json:"trustProxyHeaders"`
	// UpdateDownloadPrefix 用于把 GitHub 资产下载改写走镜像；留空表示直连。
	UpdateDownloadPrefix string `json:"updateDownloadPrefix"`
	// MultiExit 控制是否把上游请求交给出口节点，保存后立即生效。
	MultiExit bool `json:"multiExit"`
	// FailClosed 为真时没有可用节点直接拒绝，不退回本机出口。
	FailClosed bool `json:"failClosed"`
	// 只读展示，来自启动参数。
	ReadOnly struct {
		SessionTTL    string `json:"sessionTtl"`
		CredentialTTL string `json:"credentialTtl"`
		AccountRate   int    `json:"accountRate"`
		NodeRate      int    `json:"nodeRate"`
		QueueMaxWait  string `json:"queueMaxWait"`
		ConfigPath    string `json:"configPath"`
	} `json:"readOnly"`
}

func (s *proxyServer) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if s.config == nil {
		writeJSON(w, http.StatusOK, settingsPayload{})
		return
	}

	if r.Method == http.MethodPost {
		var request struct {
			// 都用指针：区分「没有这个字段」和「显式清空 / 关闭」，
			// 否则只改开关的一次保存会把公开地址清空。
			PublicURL            *string `json:"publicUrl"`
			MultiExit            *bool   `json:"multiExit"`
			FailClosed           *bool   `json:"failClosed"`
			RateLimit            *int    `json:"rateLimit"`
			MaxInFlight          *int    `json:"maxInFlight"`
			AccountRate          *int    `json:"accountRate"`
			AccountBurst         *int    `json:"accountBurst"`
			NodeRate             *int    `json:"nodeRate"`
			NodeBurst            *int    `json:"nodeBurst"`
			QueueMaxWaitMS       *int    `json:"queueMaxWaitMs"`
			TrustProxyHeader     *bool   `json:"trustProxyHeaders"`
			UpdateDownloadPrefix *string `json:"updateDownloadPrefix"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
			return
		}

		if request.PublicURL != nil {
			value := strings.TrimSpace(*request.PublicURL)
			if value != "" {
				parsed, err := url.Parse(value)
				if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "需要一个完整的 http(s) 地址，例如 https://proxy.example.com"})
					return
				}
				value = strings.TrimRight(value, "/")
			}
			if err := s.config.setSetting("public_url", value); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeAuditTrail("settings_update", s.adminUser, "public_url="+value)
		}

		if request.MultiExit != nil {
			enabled := *request.MultiExit
			if enabled && !s.hasNodeCredential() {
				writeJSON(w, http.StatusBadRequest, map[string]string{
					"error": "还没有任何节点凭据：先在「出口节点」添加节点，或设置 --node-token",
				})
				return
			}
			if err := s.config.setSetting("multi_exit_enabled", boolText(enabled)); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			// 内存开关立即生效：下一个请求就按新状态派发，不需要重启。
			s.multiExit.Store(enabled)
			writeAuditTrail("settings_update", s.adminUser, "multi_exit="+boolText(enabled))
		}

		if request.FailClosed != nil {
			enabled := *request.FailClosed
			if err := s.config.setSetting("fail_closed", boolText(enabled)); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			s.failClosed.Store(enabled)
			writeAuditTrail("settings_update", s.adminUser, "fail_closed="+boolText(enabled))
		}

		if err := s.saveRuntimeSettings(request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}

	payload := settingsPayload{
		PublicURL:  s.config.setting("public_url", ""),
		MultiExit:  s.multiExit.Load(),
		FailClosed: s.failClosed.Load(),
	}
	if s.limiter != nil {
		payload.RateLimit, payload.MaxInFlight = s.limiter.settings()
	}
	if s.accountLimiter != nil {
		payload.AccountRate, payload.AccountBurst, _ = s.accountLimiter.settings()
	}
	if s.nodeLimiter != nil {
		payload.NodeRate, payload.NodeBurst, _ = s.nodeLimiter.settings()
	}
	if s.accountLimiter != nil {
		_, _, maxWait := s.accountLimiter.settings()
		payload.QueueMaxWaitMS = int(maxWait / time.Millisecond)
	}
	payload.TrustProxyHeader = s.trustProxyHeaders.Load()
	payload.UpdateDownloadPrefix = s.config.setting("update_download_prefix", "")
	payload.ReadOnly.SessionTTL = s.sessionTTL.String()
	payload.ReadOnly.CredentialTTL = s.credentialTTL.String()
	payload.ReadOnly.ConfigPath = s.config.path
	if s.accountLimiter != nil {
		stats := s.accountLimiter.stats()
		payload.ReadOnly.AccountRate = stats.RatePerSecond
		payload.ReadOnly.QueueMaxWait = formatMillis(stats.MaxWaitMS)
	}
	if s.nodeLimiter != nil {
		payload.ReadOnly.NodeRate = s.nodeLimiter.stats().RatePerSecond
	}
	writeJSON(w, http.StatusOK, payload)
}

func formatMillis(value int64) string {
	if value <= 0 {
		return "0"
	}
	seconds := value / 1000
	if seconds < 60 {
		return itoa(seconds) + " 秒"
	}
	return itoa(seconds/60) + " 分钟"
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 20)
	for value > 0 {
		digits = append(digits, byte('0'+value%10))
		value /= 10
	}
	for left, right := 0, len(digits)-1; left < right; left, right = left+1, right-1 {
		digits[left], digits[right] = digits[right], digits[left]
	}
	return string(digits)
}

// handleAdminSystem 返回 CPU、内存、网络采样。
func (s *proxyServer) handleAdminSystem(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if s.system == nil {
		writeJSON(w, http.StatusOK, systemSnapshot{Supported: false})
		return
	}
	writeJSON(w, http.StatusOK, s.system.snapshot())
}

// boolText 把布尔写成配置库里的稳定文本。
func boolText(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

// runtimeSettings 是一次可热改的运行参数集合，全部字段可选。
type runtimeSettings struct {
	PublicURL        *string `json:"publicUrl"`
	MultiExit        *bool   `json:"multiExit"`
	RateLimit        *int    `json:"rateLimit"`
	MaxInFlight      *int    `json:"maxInFlight"`
	AccountRate      *int    `json:"accountRate"`
	AccountBurst     *int    `json:"accountBurst"`
	NodeRate         *int    `json:"nodeRate"`
	NodeBurst        *int    `json:"nodeBurst"`
	QueueMaxWaitMS   *int    `json:"queueMaxWaitMs"`
	TrustProxyHeader *bool   `json:"trustProxyHeaders"`
}

// saveRuntimeSettings 校验并把可热改的参数写进配置库，同时更新内存。
//
// 校验在上限里做：这些值直接影响上游压力与内存占用，写错一个就可能把自己打挂。
func (s *proxyServer) saveRuntimeSettings(request struct {
	PublicURL            *string `json:"publicUrl"`
	MultiExit            *bool   `json:"multiExit"`
	FailClosed           *bool   `json:"failClosed"`
	RateLimit            *int    `json:"rateLimit"`
	MaxInFlight          *int    `json:"maxInFlight"`
	AccountRate          *int    `json:"accountRate"`
	AccountBurst         *int    `json:"accountBurst"`
	NodeRate             *int    `json:"nodeRate"`
	NodeBurst            *int    `json:"nodeBurst"`
	QueueMaxWaitMS       *int    `json:"queueMaxWaitMs"`
	TrustProxyHeader     *bool   `json:"trustProxyHeaders"`
	UpdateDownloadPrefix *string `json:"updateDownloadPrefix"`
}) error {
	if s.config == nil {
		return nil
	}

	changed := make([]string, 0, 8)
	store := func(key, value string) error {
		if err := s.config.setSetting(key, value); err != nil {
			return err
		}
		changed = append(changed, key+"="+value)
		return nil
	}

	if request.RateLimit != nil {
		value := *request.RateLimit
		if value < 0 || value > 100000 {
			return errors.New("会话限流应在 0 到 100000 次/分之间")
		}
		if err := store("rate_limit_per_minute", itoa(int64(value))); err != nil {
			return err
		}
		s.limiter.update(value, s.maxInFlightValue())
	}
	if request.MaxInFlight != nil {
		value := *request.MaxInFlight
		if value < 0 || value > 4096 {
			return errors.New("全局并发应在 0 到 4096 之间")
		}
		if err := store("max_in_flight", itoa(int64(value))); err != nil {
			return err
		}
		s.limiter.update(s.rateLimitValue(), value)
	}
	if request.AccountRate != nil {
		value := *request.AccountRate
		if value < 0 || value > 1000 {
			return errors.New("学号限流应在 0 到 1000 次/秒之间")
		}
		if err := store("account_rate_limit", itoa(int64(value))); err != nil {
			return err
		}
		s.accountLimiter.update(value, s.accountBurstValue(), s.queueMaxWaitValue())
	}
	if request.AccountBurst != nil {
		value := *request.AccountBurst
		if value < 0 || value > 10000 {
			return errors.New("学号突发容量应在 0 到 10000 之间")
		}
		if err := store("account_burst", itoa(int64(value))); err != nil {
			return err
		}
		s.accountLimiter.update(s.accountRateValue(), value, s.queueMaxWaitValue())
	}
	if request.NodeRate != nil {
		value := *request.NodeRate
		if value < 0 || value > 1000 {
			return errors.New("节点限流应在 0 到 1000 次/秒之间")
		}
		if err := store("node_rate_limit", itoa(int64(value))); err != nil {
			return err
		}
		s.nodeLimiter.update(value, s.nodeBurstValue(), s.queueMaxWaitValue())
	}
	if request.NodeBurst != nil {
		value := *request.NodeBurst
		if value < 0 || value > 10000 {
			return errors.New("节点突发容量应在 0 到 10000 之间")
		}
		if err := store("node_burst", itoa(int64(value))); err != nil {
			return err
		}
		s.nodeLimiter.update(s.nodeRateValue(), value, s.queueMaxWaitValue())
	}
	if request.QueueMaxWaitMS != nil {
		value := *request.QueueMaxWaitMS
		if value < 0 || value > 300000 {
			return errors.New("排队上限应在 0 到 300000 毫秒之间")
		}
		wait := time.Duration(value) * time.Millisecond
		if err := store("queue_max_wait_ms", itoa(int64(value))); err != nil {
			return err
		}
		s.accountLimiter.update(s.accountRateValue(), s.accountBurstValue(), wait)
		s.nodeLimiter.update(s.nodeRateValue(), s.nodeBurstValue(), wait)
	}
	if request.TrustProxyHeader != nil {
		value := *request.TrustProxyHeader
		if err := store("trust_proxy_headers", boolText(value)); err != nil {
			return err
		}
		// 这个开关让代理相信客户端可伪造的请求头，必须在界面上明确提示风险。
		s.trustProxyHeaders.Store(value)
	}

	if request.UpdateDownloadPrefix != nil {
		value := strings.TrimSpace(*request.UpdateDownloadPrefix)
		if value != "" {
			parsed, err := url.Parse(value)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				return errors.New("下载前缀需要一个完整的 http(s) 地址，例如 https://gh-proxy.com/")
			}
			value = strings.TrimRight(value, "/")
		}
		if err := store("update_download_prefix", value); err != nil {
			return err
		}
	}

	if len(changed) > 0 {
		writeAuditTrail("settings_update", s.adminUser, strings.Join(changed, ","))
	}
	return nil
}

// 下面几个小方法读当前值，用于「只改一个字段时保持其余不变」。
func (s *proxyServer) rateLimitValue() int {
	if s.limiter == nil {
		return 0
	}
	value, _ := s.limiter.settings()
	return value
}

func (s *proxyServer) maxInFlightValue() int {
	if s.limiter == nil {
		return 0
	}
	_, value := s.limiter.settings()
	return value
}

func (s *proxyServer) accountRateValue() int {
	if s.accountLimiter == nil {
		return 0
	}
	value, _, _ := s.accountLimiter.settings()
	return value
}

func (s *proxyServer) accountBurstValue() int {
	if s.accountLimiter == nil {
		return 0
	}
	_, value, _ := s.accountLimiter.settings()
	return value
}

func (s *proxyServer) nodeRateValue() int {
	if s.nodeLimiter == nil {
		return 0
	}
	value, _, _ := s.nodeLimiter.settings()
	return value
}

func (s *proxyServer) nodeBurstValue() int {
	if s.nodeLimiter == nil {
		return 0
	}
	_, value, _ := s.nodeLimiter.settings()
	return value
}

func (s *proxyServer) queueMaxWaitValue() time.Duration {
	if s.accountLimiter == nil {
		return 0
	}
	_, _, wait := s.accountLimiter.settings()
	return wait
}

// loadRuntimeSettings 启动时用配置库覆盖命令行参数。
//
// 后台改过的限速与开关要能跨重启保持，否则重启一次就退回 env 里的旧值，
// 运维会看到「改了又变回去」的怪现象。
func (s *proxyServer) loadRuntimeSettings() {
	if s.config == nil {
		return
	}
	if s.limiter != nil {
		rate := s.config.settingInt("rate_limit_per_minute", s.rateLimitValue())
		maxInFlight := s.config.settingInt("max_in_flight", s.maxInFlightValue())
		s.limiter.update(rate, maxInFlight)
	}
	accountRate := s.accountRateValue()
	accountBurst := s.accountBurstValue()
	nodeRate := s.nodeRateValue()
	nodeBurst := s.nodeBurstValue()
	wait := s.queueMaxWaitValue()
	if s.accountLimiter != nil {
		accountRate = s.config.settingInt("account_rate_limit", accountRate)
		accountBurst = s.config.settingInt("account_burst", accountBurst)
		s.accountLimiter.update(accountRate, accountBurst, wait)
	}
	if s.nodeLimiter != nil {
		nodeRate = s.config.settingInt("node_rate_limit", nodeRate)
		nodeBurst = s.config.settingInt("node_burst", nodeBurst)
		s.nodeLimiter.update(nodeRate, nodeBurst, wait)
	}
	if raw := s.config.settingInt("queue_max_wait_ms", -1); raw >= 0 {
		wait = time.Duration(raw) * time.Millisecond
		s.accountLimiter.update(accountRate, accountBurst, wait)
		s.nodeLimiter.update(nodeRate, nodeBurst, wait)
	}
	s.trustProxyHeaders.Store(s.config.settingBool("trust_proxy_headers", s.trustProxyHeaders.Load()))

	rate, inFlight := s.limiter.settings()
	log.Printf("[settings] 生效值 rate=%d/min maxInFlight=%d account=%d/%d node=%d/%d wait=%s trustProxy=%v",
		rate, inFlight, accountRate, accountBurst, nodeRate, nodeBurst, wait, s.trustProxyHeaders.Load())
}

// hasNodeCredential 判断是否存在可用的节点认证方式。
//
// 三种来源：共享令牌、按节点配置的令牌、后台节点目录里登记过的节点。
// 只检查前两种会漏掉最常见的情况——节点是在后台创建的，令牌以哈希形式
// 存在 config.db，命令行自然为空。
func (s *proxyServer) hasNodeCredential() bool {
	if s.agentToken != "" || len(s.nodeTokens) > 0 {
		return true
	}
	if s.nodeDir == nil {
		return false
	}
	for _, record := range s.nodeDir.PublicList() {
		if record.Enabled {
			return true
		}
	}
	return false
}
