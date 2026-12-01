package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// 应用日志文件 + 内置轮转。
//
// 默认仍然输出到 stdout（systemd 收进 journal，journal 自己有轮转）。
// 需要单独留文件时配置 --log-file，按大小切分并保留若干份，不依赖 logrotate——
// copytruncate 会让进程内的写入位置错乱，内置轮转更稳。
type rotatingWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	backups  int
	file     *os.File
	size     int64
}

func newRotatingWriter(path string, maxBytes int64, backups int) (*rotatingWriter, error) {
	if maxBytes <= 0 {
		maxBytes = 10 << 20 // 10MB
	}
	if backups <= 0 {
		backups = 5
	}
	writer := &rotatingWriter{path: path, maxBytes: maxBytes, backups: backups}
	if err := writer.openLocked(); err != nil {
		return nil, err
	}
	return writer, nil
}

func (w *rotatingWriter) openLocked() error {
	if err := os.MkdirAll(filepath.Dir(w.path), 0o750); err != nil {
		return err
	}
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	stat, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	w.file = file
	w.size = stat.Size()
	return nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// rotateLocked 把当前文件改成 .1，旧的依次后移，超出 backups 的删除。
func (w *rotatingWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}

	// 先删最旧的一份，避免 rename 时撞名。
	oldest := fmt.Sprintf("%s.%d", w.path, w.backups)
	_ = os.Remove(oldest)

	for index := w.backups - 1; index >= 1; index-- {
		from := fmt.Sprintf("%s.%d", w.path, index)
		to := fmt.Sprintf("%s.%d", w.path, index+1)
		if _, err := os.Stat(from); err == nil {
			_ = os.Rename(from, to)
		}
	}
	if _, err := os.Stat(w.path); err == nil {
		_ = os.Rename(w.path, w.path+".1")
	}

	if err := w.openLocked(); err != nil {
		return err
	}
	w.size = 0
	return nil
}

// Close 在退出时收尾。
func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// listLogFiles 只用于测试与排查，返回当前存在的轮转文件。
func listLogFiles(path string) []string {
	matches, _ := filepath.Glob(path + ".*")
	sort.Slice(matches, func(i, j int) bool {
		return strings.Compare(matches[i], matches[j]) < 0
	})
	return matches
}
