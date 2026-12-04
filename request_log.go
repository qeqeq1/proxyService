package main

import "sync"

// nodeLabel 把空节点显示成「本机」。
func nodeLabel(node string) string {
	if node == "" {
		return "本机"
	}
	return node
}

// routeInfo 记录本次请求实际使用的出口。
//
// 由 handleRequest 放进 context，routingTransport 在选定节点后写入。
// node 为空表示请求由 controller 本机发出。
type routeInfo struct {
	attempted bool
	node      string
}

type routeKey struct{}

// requestRecord 是后台「最近请求」的一行。
//
// 只记录定位问题需要的字段：谁（学号）、去哪（目标与路径）、走的哪个出口、
// 结果如何。不含请求参数与响应内容。
type requestRecord struct {
	At      string `json:"at"`
	Account string `json:"account,omitempty"`
	Host    string `json:"host"`
	Path    string `json:"path,omitempty"`
	// Node 为空表示由 controller 本机出口发出。
	Node   string `json:"node,omitempty"`
	Status int    `json:"status"`
	// Error 是代理失败时的原始错误，成功时为空。
	Error  string `json:"error,omitempty"`
	Millis int64  `json:"millis"`
	Bytes  int    `json:"bytes"`
	// Outcome 是分类结果，只有落盘的历史日志需要，内存列表不必展示。
	Outcome string `json:"outcome,omitempty"`
}

const requestLogLimit = 200

// requestLog 是固定长度的环形缓冲，进程重启即清空。
type requestLog struct {
	mu      sync.Mutex
	records []requestRecord
}

func newRequestLog() *requestLog {
	return &requestLog{records: make([]requestRecord, 0, requestLogLimit)}
}

func (l *requestLog) add(record requestRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.records = append(l.records, record)
	if len(l.records) > requestLogLimit {
		l.records = l.records[len(l.records)-requestLogLimit:]
	}
}

// latest 返回最近的记录，新的在前。
func (l *requestLog) latest(limit int) []requestRecord {
	l.mu.Lock()
	defer l.mu.Unlock()

	if limit <= 0 || limit > len(l.records) {
		limit = len(l.records)
	}
	out := make([]requestRecord, limit)
	copy(out, l.records[len(l.records)-limit:])
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
