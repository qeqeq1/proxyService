package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// adminNode 是后台节点表的一行：目录信息 + 在线运行时状态。
type adminNode struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Pool    string `json:"pool,omitempty"`
	Note    string `json:"note,omitempty"`
	Enabled bool   `json:"enabled"`
	Online  bool   `json:"online"`
	// Tunnel 是数据面隧道。Online 只代表 agent 在轮询心跳，
	// 隧道断了照样 online，但请求会退回 controller 直连。
	Tunnel   bool   `json:"tunnel"`
	State    string `json:"state,omitempty"`
	PublicIP string `json:"publicIp,omitempty"`
	// Region 是 publicIp 的属地，由 pconline 查得，缺失时为空。
	Region    string `json:"region,omitempty"`
	Version   string `json:"version,omitempty"`
	RateLimit int    `json:"rateLimit,omitempty"`
	// Weight 是容量权重，MaxTasks 是并发上限，都由后台人工指定。
	Weight   int `json:"weight,omitempty"`
	MaxTasks int `json:"maxTasks,omitempty"`
	// Host 是 agent 上报的资源信息。
	Host     *hostInfo `json:"host,omitempty"`
	Freezes  int64     `json:"freezes"`
	Tasks    int64     `json:"tasks"`
	Errors   int64     `json:"errors"`
	Inflight int       `json:"inflight"`
	LastSeen string    `json:"lastSeen,omitempty"`
	Drain    string    `json:"drainUntil,omitempty"`
}

func (s *proxyServer) handleAdminNodes(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	rows := s.adminNodeRows()
	// 属地在 handler 里补，不放进 adminNodeRows：那里是纯数据合并，
	// 混进一次外部查询会让单元测试有网络依赖。
	for index := range rows {
		rows[index].Region = adminGeo.lookup(rows[index].PublicIP)
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": rows})
}

// adminNodeRows 把在线节点与节点目录合并成后台表格的行。
//
// 两者分开存：运行时状态来自 agent 心跳，名称、权重、启停来自目录。
// agent 上报的 Host 必须在这里带上，否则后台只能看到 IP 与版本。
func (s *proxyServer) adminNodeRows() []adminNode {
	rows := make(map[string]*adminNode)
	if s.nodes != nil {
		for _, info := range s.nodes.Snapshot() {
			rows[info.ID] = &adminNode{
				ID: info.ID,
				// 没有目录记录的节点（共享令牌注册）默认是启用状态，
				// 否则后台会把它显示成「已禁用」。
				Enabled:  true,
				Online:   true,
				Tunnel:   info.Tunnel,
				State:    info.State,
				PublicIP: info.PublicIP,
				Version:  info.Version,
				Pool:     info.Pool,
				Host:     info.Host,
				Freezes:  info.Freezes,
				Tasks:    info.Tasks,
				Errors:   info.Errors,
				Inflight: info.Inflight,
				LastSeen: info.LastSeen,
				Drain:    info.DrainUntil,
			}
		}
	}
	if s.nodeDir != nil {
		for _, record := range s.nodeDir.PublicList() {
			row, ok := rows[record.ID]
			if !ok {
				row = &adminNode{ID: record.ID}
				rows[record.ID] = row
			}
			row.Name = record.Name
			row.Pool = record.Pool
			row.Note = record.Note
			row.Enabled = record.Enabled
			row.RateLimit = record.RateLimit
			row.Weight = record.Weight
			row.MaxTasks = record.MaxTasks
		}
	}

	list := make([]adminNode, 0, len(rows))
	for _, row := range rows {
		list = append(list, *row)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// handleAdminNodeAction 处理节点的创建、重置令牌、启停、改参数和删除。
func (s *proxyServer) handleAdminNodeAction(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.nodeDir == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "节点目录未启用"})
		return
	}

	var request struct {
		Action    string  `json:"action"`
		ID        string  `json:"id"`
		Name      *string `json:"name"`
		Pool      *string `json:"pool"`
		Note      *string `json:"note"`
		Enabled   *bool   `json:"enabled"`
		RateLimit *int    `json:"rateLimit"`
		Weight    *int    `json:"weight"`
		MaxTasks  *int    `json:"maxTasks"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}
	// 名称、分组、备注用指针：没带的字段保持原值，
	// 否则「只改权重」的一次保存会把名称清空。
	text := func(value *string) string {
		if value == nil {
			return ""
		}
		return *value
	}

	switch request.Action {
	case "create":
		token, err := s.nodeDir.Create(request.ID, text(request.Name), text(request.Pool))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeAuditTrail("node_create", s.adminUser, request.ID)
		writeJSON(w, http.StatusOK, map[string]any{
			"token":   token,
			"id":      request.ID,
			"command": s.agentInstallCommand(r, request.ID, token),
		})
	case "rotate":
		token, err := s.nodeDir.Rotate(request.ID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeAuditTrail("node_rotate", s.adminUser, request.ID)
		writeJSON(w, http.StatusOK, map[string]any{
			"token":   token,
			"id":      request.ID,
			"command": s.agentInstallCommand(r, request.ID, token),
		})
	case "delete":
		if err := s.nodeDir.Delete(request.ID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.nodes != nil {
			s.nodes.Remove(request.ID)
		}
		s.closeNodeTransport(request.ID)
		writeAuditTrail("node_delete", s.adminUser, request.ID)
		writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
	case "update", "enable", "disable":
		update := nodeUpdate{
			Name:      request.Name,
			Pool:      request.Pool,
			Note:      request.Note,
			Enabled:   request.Enabled,
			RateLimit: request.RateLimit,
			Weight:    request.Weight,
			MaxTasks:  request.MaxTasks,
		}
		if request.Action == "enable" {
			enabled := true
			update.Enabled = &enabled
		}
		if request.Action == "disable" {
			enabled := false
			update.Enabled = &enabled
		}
		if err := s.nodeDir.Update(request.ID, update); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		// 禁用立刻生效：在线节点当场摘掉，不等下一次心跳。
		if s.nodes != nil {
			if node := s.nodes.get(request.ID); node != nil {
				s.applyNodeLimits(node)
			}
		}
		writeAuditTrail("node_"+request.Action, s.adminUser, request.ID)
		writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "未知的 action"})
	}
}

// agentInstallCommand 生成一条可直接粘贴的安装命令。
//
// 控制器地址优先用 --public-url；没配置时按当前请求推断，避免生成 127.0.0.1。
// 脚本走镜像前缀：agent 所在网络通常打不开 raw.githubusercontent.com。
func (s *proxyServer) agentInstallCommand(r *http.Request, id, token string) string {
	base := ""
	if s.config != nil {
		base = strings.TrimRight(s.config.setting("public_url", ""), "/")
	}
	if base == "" {
		base = strings.TrimRight(s.publicURL, "/")
	}
	if base == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}

	const script = "https://gh-proxy.com/https://raw.githubusercontent.com/qeqeq1/proxyService/main/deploy/bootstrap.sh"
	return fmt.Sprintf(
		`curl -fsSL "%s" | sudo bash -s -- --agent --controller-url %s --node-id %s --node-token %s`,
		script, base, id, token,
	)
}
