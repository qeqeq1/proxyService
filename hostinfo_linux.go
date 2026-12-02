//go:build linux

package main

import "syscall"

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
