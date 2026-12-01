package main

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 系统指标：CPU、内存、网络收发速率。
//
// 只读 /proc，不引第三方库，也不依赖 cgo。Windows 没有 /proc，接口返回
// supported=false，前端据此隐藏卡片，而不是显示一堆 0。
const systemHistoryLen = 120

type systemSample struct {
	At    string  `json:"at"`
	CPU   float64 `json:"cpu"`
	Mem   float64 `json:"mem"`
	RxKBs float64 `json:"rxKBs"`
	TxKBs float64 `json:"txKBs"`
}

type systemSnapshot struct {
	Supported bool           `json:"supported"`
	CPU       float64        `json:"cpu"`
	Mem       float64        `json:"mem"`
	MemUsed   uint64         `json:"memUsed"`
	MemTotal  uint64         `json:"memTotal"`
	RxKBs     float64        `json:"rxKBs"`
	TxKBs     float64        `json:"txKBs"`
	Uptime    string         `json:"uptime"`
	History   []systemSample `json:"history"`
}

type systemSampler struct {
	mu sync.Mutex

	supported bool
	lastAt    time.Time
	lastIdle  uint64
	lastTotal uint64
	lastRx    uint64
	lastTx    uint64

	current  systemSample
	history  []systemSample
	started  time.Time
}

func newSystemSampler() *systemSampler {
	sampler := &systemSampler{
		supported: runtime.GOOS == "linux",
		started:   time.Now(),
	}
	if !sampler.supported {
		return sampler
	}
	sampler.lastIdle, sampler.lastTotal, _ = readCPUTimes()
	sampler.lastRx, sampler.lastTx, _ = readNetBytes()
	sampler.lastAt = time.Now()
	return sampler
}

// loop 每 2 秒采一次，保留最近 120 个点（约 4 分钟）。
func (s *systemSampler) loop(stop <-chan struct{}) {
	if !s.supported {
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.sample()
		}
	}
}

func (s *systemSampler) sample() {
	idle, total, okCPU := readCPUTimes()
	rx, tx, okNet := readNetBytes()
	memUsed, memTotal, okMem := readMem()
	if !okCPU || !okNet || !okMem {
		return
	}

	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	seconds := now.Sub(s.lastAt).Seconds()
	if seconds <= 0 {
		return
	}

	var cpu float64
	if total > s.lastTotal {
		cpu = 100 * (1 - float64(idle-s.lastIdle)/float64(total-s.lastTotal))
	}
	point := systemSample{
		At:    now.Format("15:04:05"),
		CPU:   round1(cpu),
		Mem:   round1(100 * float64(memUsed) / float64(memTotal)),
		RxKBs: round1(float64(rx-s.lastRx) / seconds / 1024),
		TxKBs: round1(float64(tx-s.lastTx) / seconds / 1024),
	}

	s.current = point
	s.history = append(s.history, point)
	if len(s.history) > systemHistoryLen {
		s.history = s.history[len(s.history)-systemHistoryLen:]
	}
	s.lastIdle, s.lastTotal = idle, total
	s.lastRx, s.lastTx = rx, tx
	s.lastAt = now
}

func (s *systemSampler) snapshot() systemSnapshot {
	if !s.supported {
		return systemSnapshot{Supported: false}
	}

	s.mu.Lock()
	current := s.current
	history := make([]systemSample, len(s.history))
	copy(history, s.history)
	started := s.started
	s.mu.Unlock()

	memUsed, memTotal, _ := readMem()
	return systemSnapshot{
		Supported: true,
		CPU:       current.CPU,
		Mem:       current.Mem,
		MemUsed:   memUsed / 1024 / 1024,
		MemTotal:  memTotal / 1024 / 1024,
		RxKBs:     current.RxKBs,
		TxKBs:     current.TxKBs,
		Uptime:    time.Since(started).Truncate(time.Second).String(),
		History:   history,
	}
}

func readCPUTimes() (idle, total uint64, ok bool) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)[1:]
		var values []uint64
		for _, field := range fields {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			values = append(values, value)
		}
		if len(values) < 4 {
			return 0, 0, false
		}
		for _, value := range values {
			total += value
		}
		// idle + iowait 都算空闲。
		idle = values[3]
		if len(values) > 4 {
			idle += values[4]
		}
		return idle, total, true
	}
	return 0, 0, false
}

func readMem() (used, total uint64, ok bool) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer file.Close()

	var memTotal, memAvailable uint64
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			memTotal = value * 1024
		case "MemAvailable:":
			memAvailable = value * 1024
		}
	}
	if memTotal == 0 {
		return 0, 0, false
	}
	return memTotal - memAvailable, memTotal, true
}

func readNetBytes() (rx, tx uint64, ok bool) {
	file, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0, false
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		name := strings.TrimSpace(parts[0])
		if name == "lo" {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) < 9 {
			continue
		}
		received, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		sent, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			continue
		}
		rx += received
		tx += sent
		ok = true
	}
	return rx, tx, ok
}

func round1(value float64) float64 {
	if value < 0 {
		value = 0
	}
	return float64(int(value*10+0.5)) / 10
}
