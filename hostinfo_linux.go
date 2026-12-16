//go:build linux

package main

import (
	"os"
	"syscall"
)

// collectDisk 统计根分区的使用率。只有 Linux 有 syscall.Statfs，
// 其他平台用 hostinfo_other.go 里的空实现。
func collectDisk(info *hostInfo) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return
	}
	total := float64(stat.Blocks) * float64(stat.Bsize)
	free := float64(stat.Bavail) * float64(stat.Bsize)
	if total <= 0 {
		return
	}
	const megabyte = 1 << 20
	info.DiskTotalMB = int64(total / megabyte)
	info.DiskUsedMB = int64((total - free) / megabyte)
	info.DiskPercent = (total - free) * 100 / total
}

// applyCgroupMemory 在容器（LXC/裸 cgroup v2）里用内存上限替换 /proc/meminfo 的宿主机值。
//
// 没装 lxcfs 时容器内 /proc/meminfo 报的是宿主机内存，直接展示会严重误导；
// cgroup v2 的 memory.max / memory.current 才是本容器的真实限额与用量。
func applyCgroupMemory(info *hostInfo) {
	rawLimit, err := os.ReadFile("/sys/fs/cgroup/memory.max")
	if err != nil {
		return
	}
	limit, ok := parseCgroupValue(string(rawLimit))
	if !ok {
		return
	}
	var current int64
	if rawCurrent, err := os.ReadFile("/sys/fs/cgroup/memory.current"); err == nil {
		if value, parsed := parseCgroupValue(string(rawCurrent)); parsed {
			current = value
		}
	}
	applyMemoryLimit(info, limit, current)
}
