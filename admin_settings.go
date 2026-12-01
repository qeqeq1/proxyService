package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// 运行设置：存放在配置库的 settings 表，后台改完即时生效，不用重启。
//
// 只放"运行时改变有意义"的值。监听地址、加密密钥这类必须在启动时确定的，
// 仍然留在命令行/env 里。
type settingsPayload struct {
	PublicURL string `json:"publicUrl"`
	// MultiExit 控制是否把上游请求交给出口节点，保存后立即生效。
	MultiExit bool `json:"multiExit"`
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
			PublicURL *string `json:"publicUrl"`
			MultiExit *bool   `json:"multiExit"`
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
			if enabled && s.agentToken == "" && len(s.nodeTokens) == 0 {
				writeJSON(w, http.StatusBadRequest, map[string]string{
					"error": "没有配置节点令牌，先设置 --node-token 或 --node-tokens 再启用",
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
	}

	payload := settingsPayload{
		PublicURL: s.config.setting("public_url", ""),
		MultiExit: s.multiExit.Load(),
	}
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
