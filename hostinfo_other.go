//go:build !linux

package main

// collectDisk 在非 Linux 平台留空：这些系统没有 /proc，也没有 syscall.Statfs。
func collectDisk(info *hostInfo) {}
