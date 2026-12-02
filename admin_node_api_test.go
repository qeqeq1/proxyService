package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// 后台节点表必须带上 agent 上报的资源信息。
// 之前 adminNode 有 Host 字段，但拼行时没有赋值，页面只能看到 IP 与版本。
func TestAdminNodeRowsKeepHostInfo(t *testing.T) {
	registry := newNodeRegistry()
	node, err := registry.Register("armstick-1", "token", "v0.1.15", "127.0.0.1")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	node.mu.Lock()
	node.Host = &hostInfo{
		Hostname:    "armstick",
		OS:          "linux",
		Arch:        "arm64",
		IPv4:        []string{"192.168.1.9"},
		Load1:       0.42,
		MemPercent:  61,
		MemTotalMB:  2048,
		DiskPercent: 73,
		DiskTotalMB: 29000,
	}
	node.mu.Unlock()

	server := &proxyServer{nodes: registry}
	rows := server.adminNodeRows()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Host == nil {
		t.Fatal("后台行丢了 agent 上报的资源信息")
	}
	if rows[0].Host.Hostname != "armstick" || rows[0].Host.Arch != "arm64" {
		t.Fatalf("host 内容不对：%+v", rows[0].Host)
	}
}

// 只改权重时不能把名称、分组、备注清空。
// 请求体里这三个字段是可选的，旧实现把它们当成空字符串一起写回。
func TestNodeUpdateKeepsOptionalFields(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	dir := newNodeDirectory(config)
	if _, err := dir.Create("armstick-1", "armstick", "home"); err != nil {
		t.Fatal(err)
	}
	server := &proxyServer{nodeDir: dir, adminSessions: newAdminSessionStore()}

	post := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/__admin__/api/nodes/action", strings.NewReader(body))
		request.RemoteAddr = "127.0.0.1:1234"
		recorder := httptest.NewRecorder()
		server.handleAdminNodeAction(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("状态 %d，响应 %s", recorder.Code, recorder.Body.String())
		}
		return recorder
	}

	post(`{"action":"update","id":"armstick-1","weight":150}`)
	record := dir.Get("armstick-1")
	if record.Name != "armstick" || record.Pool != "home" {
		t.Fatalf("只改权重后名称或分组被清空：%+v", record)
	}
	if record.Weight != 150 {
		t.Fatalf("权重 = %d，期望 150", record.Weight)
	}

	post(`{"action":"update","id":"armstick-1","name":"书房那台"}`)
	if name := dir.Get("armstick-1").Name; name != "书房那台" {
		t.Fatalf("改名后 name = %q", name)
	}
}
