package main

import (
	"net"
	"testing"
)

// 本机信息至少能采集到主机名与架构；Linux 下还应有负载与内存。
func TestCollectHostInfo(t *testing.T) {
	info := collectHostInfo()
	if info == nil {
		t.Fatal("返回为空")
	}
	if info.Arch == "" || info.OS == "" {
		t.Fatalf("缺少平台信息: %+v", info)
	}
	t.Logf("hostname=%s os=%s arch=%s ipv4=%v ipv6=%d load=%.2f mem=%.1f%% disk=%.1f%%",
		info.Hostname, info.OS, info.Arch, info.IPv4, len(info.IPv6),
		info.Load1, info.MemPercent, info.DiskPercent)
}

// Tailscale 地址判断：100.64/10 属于该段。
func TestIsTailscaleCIDR(t *testing.T) {
	ip := parseIPv4Helper("100.101.102.103")
	if ip == nil || !isTailscaleCIDR(ip) {
		t.Fatal("100.101.102.103 应属于 Tailscale 段")
	}
	other := parseIPv4Helper("192.168.1.1")
	if other == nil || isTailscaleCIDR(other) {
		t.Fatal("192.168.1.1 不属于 Tailscale 段")
	}
}

func parseIPv4Helper(raw string) net.IP {
	return net.ParseIP(raw).To4()
}
