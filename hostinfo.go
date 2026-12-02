package main

import (
	"bufio"
	"errors"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// hostInfo 是 agent 上报的自身状况，用于后台判断节点能不能接更多任务。
//
// 只上报聚合值，不含任何用户信息。采集放在 agent 侧，controller 只负责展示与
// 供人工调整权重。
type hostInfo struct {
	Hostname    string   `json:"hostname,omitempty"`
	OS          string   `json:"os,omitempty"`
	Arch        string   `json:"arch,omitempty"`
	IPv4        []string `json:"ipv4,omitempty"`
	IPv6        []string `json:"ipv6,omitempty"`
	Tailscale   string   `json:"tailscale,omitempty"`
	Load1       float64  `json:"load1,omitempty"`
	CPUPercent  float64  `json:"cpuPercent,omitempty"`
	MemPercent  float64  `json:"memPercent,omitempty"`
	MemUsedMB   int64    `json:"memUsedMb,omitempty"`
	MemTotalMB  int64    `json:"memTotalMb,omitempty"`
	DiskPercent float64  `json:"diskPercent,omitempty"`
	DiskUsedMB  int64    `json:"diskUsedMb,omitempty"`
	DiskTotalMB int64    `json:"diskTotalMb,omitempty"`
	UpdatedAt   string   `json:"updatedAt,omitempty"`
}

// collectHostInfo 采集一次本机信息，失败的项目留空。
func collectHostInfo() *hostInfo {
	info := &hostInfo{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if name, err := os.Hostname(); err == nil {
		info.Hostname = name
	}
	collectAddresses(info)
	if runtime.GOOS == "linux" {
		collectLoad(info)
		collectCPU(info)
		collectMemory(info)
		collectDisk(info)
	}
	return info
}

// cpuSample 保存上一次读到的 /proc/stat 累计值。
//
// CPU 占用率只能由两次采样之差算出。心跳间隔 25 秒，直接用上一次的值，
// 不必为了取样在采集函数里 sleep。
var cpuSample struct {
	sync.Mutex
	total uint64
	idle  uint64
	valid bool
}

// collectCPU 用相邻两次 /proc/stat 的差值算占用率，第一次调用留空。
func collectCPU(info *hostInfo) {
	total, idle, err := readCPUStat()
	if err != nil {
		return
	}
	cpuSample.Lock()
	defer cpuSample.Unlock()
	if cpuSample.valid && total > cpuSample.total && idle >= cpuSample.idle {
		deltaTotal := total - cpuSample.total
		deltaIdle := idle - cpuSample.idle
		if deltaTotal > 0 {
			info.CPUPercent = float64(deltaTotal-deltaIdle) * 100 / float64(deltaTotal)
		}
	}
	cpuSample.total, cpuSample.idle, cpuSample.valid = total, idle, true
}

// readCPUStat 读 /proc/stat 第一行，返回总时间与空闲时间（单位是内核 jiffies）。
func readCPUStat() (total, idle uint64, err error) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()
	fields := strings.Fields(readFirstLine(file))
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, errors.New("无法解析 /proc/stat")
	}
	for index, raw := range fields[1:] {
		value, parseErr := strconv.ParseUint(raw, 10, 64)
		if parseErr != nil {
			continue
		}
		total += value
		if index == 3 || index == 4 { // idle 与 iowait 都算空闲
			idle += value
		}
	}
	return total, idle, nil
}

// collectAddresses 收集非回环地址，并单独挑出 Tailscale 的那个。
//
// Tailscale 的地址段是 100.64.0.0/10（CGNAT）或用 fd7a:115c:a1e0::/48 的 v6，
// 接口名通常带 tailscale。两者任一命中就认为它是 Tailscale 地址。
func collectAddresses(info *hostInfo) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		// Windows 的接口名是 "Tailscale"，Linux 是 "tailscale0"，统一转小写判断。
		lower := strings.ToLower(iface.Name)
		isTailscaleIface := strings.HasPrefix(lower, "tailscale") || strings.HasPrefix(lower, "utun")
		for _, address := range addresses {
			ipnet, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				info.IPv4 = append(info.IPv4, v4.String())
				if info.Tailscale == "" && (isTailscaleCIDR(v4) || isTailscaleIface) {
					info.Tailscale = v4.String()
				}
				continue
			}
			info.IPv6 = append(info.IPv6, ip.String())
			if info.Tailscale == "" && isTailscaleIface {
				info.Tailscale = ip.String()
			}
		}
	}
}

// isTailscaleCIDR 判断是否落在 100.64.0.0/10。
func isTailscaleCIDR(ip net.IP) bool {
	_, block, err := net.ParseCIDR("100.64.0.0/10")
	if err != nil {
		return false
	}
	return block.Contains(ip)
}

// collectLoad 读 /proc/loadavg 的一分钟负载。
func collectLoad(info *hostInfo) {
	file, err := os.Open("/proc/loadavg")
	if err != nil {
		return
	}
	defer file.Close()
	fields := strings.Fields(readFirstLine(file))
	if len(fields) == 0 {
		return
	}
	if value, err := strconv.ParseFloat(fields[0], 64); err == nil {
		info.Load1 = value
	}
}

// collectMemory 读 /proc/meminfo 计算内存占用率。
func collectMemory(info *hostInfo) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return
	}
	defer file.Close()

	var total, available int64
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = value
		case "MemAvailable:":
			available = value
		}
	}
	if total <= 0 {
		return
	}
	info.MemTotalMB = total / 1024
	used := total - available
	if used < 0 {
		used = 0
	}
	info.MemUsedMB = used / 1024
	info.MemPercent = float64(used) * 100 / float64(total)
}

func readFirstLine(file *os.File) string {
	scanner := bufio.NewScanner(file)
	if scanner.Scan() {
		return scanner.Text()
	}
	return ""
}
