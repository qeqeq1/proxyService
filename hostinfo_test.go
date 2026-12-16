package main

import (
	"encoding/json"
	"net"
	"strings"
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

// 节点表按这些 json 键读取，键名改了前端就又「看不见」参数。
// 0 值也必须出现，否则空闲节点的 CPU/带宽会被前端当成没有数据。
func TestHostInfoJSONKeysMatchAdminUI(t *testing.T) {
	info := hostInfo{
		Hostname: "h", CPUPercent: 12.5, MemPercent: 23, MemUsedMB: 28, MemTotalMB: 122,
		DiskPercent: 10.5, DiskUsedMB: 55, DiskTotalMB: 525, NetRxKBps: 1.5, NetTxKBps: 0.5,
	}
	raw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	keys := []string{"cpuPercent", "memPercent", "memUsedMb", "memTotalMb", "diskPercent", "diskUsedMb", "diskTotalMb", "netRxKBps", "netTxKBps"}
	for _, key := range keys {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("序列化结果缺少 %s：%s", key, raw)
		}
	}
	zeroRaw, err := json.Marshal(hostInfo{})
	if err != nil {
		t.Fatal(err)
	}
	var zero map[string]any
	if err := json.Unmarshal(zeroRaw, &zero); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if _, ok := zero[key]; !ok {
			t.Fatalf("零值缺少 %s：%s", key, zeroRaw)
		}
	}
}

func parseIPv4Helper(raw string) net.IP {
	return net.ParseIP(raw).To4()
}

// /proc/net/dev 的收发字节汇总要跳过 lo，且跳过两行表头与坏行。
func TestParseNetDevSkipsLoopback(t *testing.T) {
	sample := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:    1000      10    0    0    0     0          0         0     2000      20    0    0    0     0       0          0
  eth0:    4096      40    0    0    0     0          0         0     8192      80    0    0    0     0       0          0
  eth1:    1024      10    0    0    0     0          0         0     2048      20    0    0    0     0       0          0
  bad: 1 2 3
`
	rx, tx, err := parseNetDev(strings.NewReader(sample))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if rx != 5120 || tx != 10240 {
		t.Fatalf("rx=%d tx=%d，期望 5120/10240（不含 lo）", rx, tx)
	}
}

// cgroup 单值文件：max、空串、负数都不是有效上限。
func TestParseCgroupValue(t *testing.T) {
	if value, ok := parseCgroupValue("128000000\n"); !ok || value != 128000000 {
		t.Fatalf("128000000 解析结果 %d %v", value, ok)
	}
	for _, raw := range []string{"", "max", "max\n", "-1", "abc"} {
		if value, ok := parseCgroupValue(raw); ok {
			t.Fatalf("%q 应判为无效，得到 %d", raw, value)
		}
	}
}

// 容器里 /proc/meminfo 报宿主机值，需要用 cgroup 上限覆盖；上限不小于宿主机总量时不覆盖。
func TestApplyMemoryLimitOverridesContainerMemory(t *testing.T) {
	info := &hostInfo{MemTotalMB: 5909, MemUsedMB: 1200, MemPercent: 20}
	if !applyMemoryLimit(info, 128000000, 29523968) {
		t.Fatal("小于宿主机总量的上限应覆盖")
	}
	if info.MemTotalMB != 122 || info.MemUsedMB != 28 {
		t.Fatalf("覆盖后 total=%d used=%d，期望 122/28", info.MemTotalMB, info.MemUsedMB)
	}
	if info.MemPercent < 22 || info.MemPercent > 23 {
		t.Fatalf("覆盖后占用率 %.2f，期望约 22.95", info.MemPercent)
	}

	host := &hostInfo{MemTotalMB: 1000, MemUsedMB: 100, MemPercent: 10}
	if applyMemoryLimit(host, int64(2<<30), 0) {
		t.Fatal("上限大于宿主机总量时不应覆盖")
	}
	if host.MemTotalMB != 1000 || host.MemUsedMB != 100 {
		t.Fatalf("未覆盖时被改了：%+v", host)
	}

	clamped := &hostInfo{MemTotalMB: 4096, MemUsedMB: 100}
	applyMemoryLimit(clamped, 100<<20, 500<<20)
	if clamped.MemUsedMB != 100 || clamped.MemTotalMB != 100 {
		t.Fatalf("超过上限的用量应截到上限：%+v", clamped)
	}

	zero := &hostInfo{MemTotalMB: 4096}
	if applyMemoryLimit(zero, 0, 0) || zero.MemTotalMB != 4096 {
		t.Fatalf("上限 0 不应覆盖：%+v", zero)
	}
}
