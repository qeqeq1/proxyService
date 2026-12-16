//go:build !linux

package main

// collectDisk 在非 Linux 平台留空：这些系统没有 /proc，也没有 syscall.Statfs。
func collectDisk(info *hostInfo) {}

// applyCgroupMemory 在非 Linux 平台留空：没有 cgroup v2 接口。
func applyCgroupMemory(info *hostInfo) {}
