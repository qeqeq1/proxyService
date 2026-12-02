package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

// 版本检查与应用分成两个接口：
//
//	POST /__admin__/api/update/check   只查 GitHub，不改状态
//	GET  /__admin__/api/update         返回上次检查结果
//	POST /__admin__/api/update/apply   人工确认后下载、验签、安装
//
// 应用必须显式传 target，不做「检查到就自动装」：升级会让服务或节点短暂不可用，
// 什么时候承担这个代价由人决定。

// cachedUpdate 是上次检查的结果，避免每次打开后台都请求 GitHub。
type cachedUpdate struct {
	info      updateInfo
	checkedAt time.Time
	checked   bool
}

func (s *proxyServer) storeUpdateInfo(info updateInfo) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.lastUpdate = cachedUpdate{info: info, checkedAt: time.Now(), checked: true}
}

func (s *proxyServer) storedUpdateInfo() cachedUpdate {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	return s.lastUpdate
}

// handleAdminUpdateCheck 触发一次检查。同步执行，超时 20 秒。
func (s *proxyServer) handleAdminUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), updateCheckTimeout+5*time.Second)
	defer cancel()

	info := s.checkForUpdate(ctx)
	s.storeUpdateInfo(info)
	writeJSON(w, http.StatusOK, info)
}

// handleAdminUpdateInfo 返回缓存的检查结果；没查过时只带当前版本。
func (s *proxyServer) handleAdminUpdateInfo(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}

	cached := s.storedUpdateInfo()
	if !cached.checked {
		writeJSON(w, http.StatusOK, updateInfo{
			Current:  version,
			Platform: platformAssetName(),
		})
		return
	}
	writeJSON(w, http.StatusOK, cached.info)
}

// handleAdminUpdateApply 执行人工确认过的更新。
func (s *proxyServer) handleAdminUpdateApply(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var request struct {
		Target   string `json:"target"`
		Expected string `json:"expected"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}

	// 人工确认的是具体版本：检查之后如果又发了新版，这里拒绝执行，
	// 避免「以为装的是刚看到的那个版本」。
	cached := s.storedUpdateInfo()
	if cached.checked && request.Expected != "" && cached.info.Latest != request.Expected {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "最新版本已变为 " + cached.info.Latest + "，请重新检查",
		})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), updateFetchTimeout)
	defer cancel()

	var (
		result *applyResult
		err    error
	)
	switch strings.ToLower(strings.TrimSpace(request.Target)) {
	case "agent":
		result, err = s.applyAgentUpdate(ctx)
	case "controller":
		result, err = s.applyControllerUpdate(ctx)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "target 只能是 agent 或 controller"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, result)

	// controller 已替换二进制，退出让 systemd 拉起新版本。
	// 稍作延迟，确保响应已经写出。
	if result.Target == "controller" {
		go func() {
			time.Sleep(800 * time.Millisecond)
			// os.Exit 不会触发 defer，也不会走 signal 的优雅退出路径。
			// 先把内存里的脏会话写进库再做 WAL 检查点，否则最多 20 秒的
			// cookie 变更会丢，用户回来时发现要重新登录。
			s.shutdown()
			os.Exit(0)
		}()
	}
}
