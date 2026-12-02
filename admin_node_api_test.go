package main

import "testing"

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
		DiskTotalGB: 29,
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
