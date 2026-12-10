package main

import (
	"bytes"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// 趋势图分三层保留：分钟级看近 3 小时，10 分钟级看近 24 小时，
	// 小时级看近 7 天。再长的跨度只降粒度，不增加内存。
	metricWindowMinutes = 180
	metricTenWindow     = 144
	metricHourWindow    = 168
	// 延时样本用固定大小环形缓冲：算 p50/p95 需要原始值，
	// 但没必要留全部请求，512 条足够稳。
	latencySampleSize = 512
	// 每个时间桶额外带一份延时直方图，用来画分位趋势。
	// 环形缓冲只有一份全局的，看不出「哪段时间变慢了」；逐桶存原始样本又太占内存，
	// 所以按下面的分档计数，桶内分位由直方图估算（常用区间误差不超过一个档宽）。
	latencyBandCount = 19
	// 目标维度最多记这么多个 host，防止被随机域名撑爆。
	maxTrackedTargets = 64
	// 异常明细只留最近这么多条，够定位问题又不会无限增长。
	maxErrorEvents = 120
)

type metricBucket struct {
	// Start 是桶的起点，粒度由所在层决定（1 分钟 / 10 分钟 / 1 小时）。
	Start      time.Time
	Requests   int
	Errors     int
	Timeouts   int
	Flagged    int
	LatencySum int64
	LatencyMax int64
	// Lat 是延时直方图，下标对应 latencyBandEdges 的档位。
	Lat [latencyBandCount]int32
}

// latencyBandEdges 是各档的下界（毫秒）。最后一档是 15000 以上，不设上界。
// 低延时区间切得细，方便看清长尾；高延时区间切得粗，反正只是趋势参考。
var latencyBandEdges = [latencyBandCount]int64{
	0, 20, 40, 60, 80, 100, 150, 200, 300, 400, 600, 800, 1200, 1600, 2400, 3200, 5000, 8000, 15000,
}

// latencyBand 返回耗时所属的档位下标。
func latencyBand(millis int64) int {
	for index := latencyBandCount - 1; index > 0; index-- {
		if millis >= latencyBandEdges[index] {
			return index
		}
	}
	return 0
}

// bucketPercentile 用桶内直方图估算分位值。
//
// 命中某一档时取该档的中点；最后一档没有上界，退回桶里的实测最大值。
func bucketPercentile(bucket *metricBucket, ratio float64) int64 {
	var total int
	for _, count := range bucket.Lat {
		total += int(count)
	}
	if total == 0 {
		return 0
	}
	target := int(math.Ceil(ratio * float64(total)))
	cumulative := 0
	for index, count := range bucket.Lat {
		cumulative += int(count)
		if cumulative < target {
			continue
		}
		if index == latencyBandCount-1 {
			return bucket.LatencyMax
		}
		return (latencyBandEdges[index] + latencyBandEdges[index+1]) / 2
	}
	return bucket.LatencyMax
}

// errorEvent 是一条异常/被拦的明细。
//
// 只记 host、路径、状态码和判定类型：不带 query（ticket 之类全在一串参数里），
// 不带响应正文，也不带账号，后台看到的是「哪个目标、哪条路径、为什么算异常」。
type errorEvent struct {
	At      string `json:"at"`
	Account string `json:"account,omitempty"`
	Host    string `json:"host"`
	Path    string `json:"path"`
	// Node 为空表示这次请求由 controller 本机出口发出。
	Node    string `json:"node,omitempty"`
	Status  int    `json:"status"`
	Error   string `json:"error,omitempty"`
	Millis  int64  `json:"millis"`
	Outcome string `json:"outcome"`
	Flagged bool   `json:"flagged"`
}

type targetMetric struct {
	Host       string
	Requests   int64
	Errors     int64
	Flagged    int64
	LastStatus int
	LastSeen   time.Time
}

// metrics 收集后台需要的运行指标。
//
// 刻意只记聚合值：不存 URL、不存 query、不存响应内容，也不存任何用户身份。
// 「被拉黑」这类判断只看状态码和几个页面特征词，够运维定位问题即可。
type metrics struct {
	mu            sync.Mutex
	minuteBuckets []metricBucket
	tenBuckets    []metricBucket
	hourBuckets   []metricBucket
	latencies     []int64
	latencyPos    int
	outcomes      map[string]int64
	targets       map[string]*targetMetric
	flagged       int64
	flaggedAt     time.Time
	startedAt     time.Time
	events        []errorEvent
}

func newMetrics() *metrics {
	return &metrics{
		outcomes:  make(map[string]int64),
		targets:   make(map[string]*targetMetric),
		startedAt: time.Now(),
	}
}

// observe 记录一次代理请求。outcome 取值见 admin 页的分组，host 只保留主机名。
func (m *metrics) observe(outcome, account, host, path, node string, status int, detail string, latency time.Duration, flagged bool) {
	if m == nil {
		return
	}
	now := time.Now()
	elapsed := latency.Milliseconds()
	m.mu.Lock()
	defer m.mu.Unlock()

	// 一次请求同时记入三层，各层按自己的粒度聚合。
	m.minuteBuckets, _ = advanceBucket(m.minuteBuckets, time.Minute, metricWindowMinutes, now)
	m.tenBuckets, _ = advanceBucket(m.tenBuckets, 10*time.Minute, metricTenWindow, now)
	m.hourBuckets, _ = advanceBucket(m.hourBuckets, time.Hour, metricHourWindow, now)

	for _, bucket := range []*metricBucket{
		&m.minuteBuckets[len(m.minuteBuckets)-1],
		&m.tenBuckets[len(m.tenBuckets)-1],
		&m.hourBuckets[len(m.hourBuckets)-1],
	} {
		bucket.Requests++
		bucket.LatencySum += elapsed
		if elapsed > bucket.LatencyMax {
			bucket.LatencyMax = elapsed
		}
		bucket.Lat[latencyBand(elapsed)]++
		if outcome != "ok" {
			bucket.Errors++
		}
		if outcome == "upstream_timeout" {
			bucket.Timeouts++
		}
		if flagged {
			bucket.Flagged++
		}
	}
	if flagged {
		m.flagged++
		m.flaggedAt = now
	}

	m.outcomes[outcome]++
	m.addLatencyLocked(elapsed)

	if (outcome != "ok" && outcome != "preflight") || flagged {
		event := errorEvent{
			At:      now.Format("15:04:05"),
			Account: account,
			Host:    host,
			Node:    node,
			Path:    trimPath(path),
			Status:  status,
			Error:   detail,
			Millis:  elapsed,
			Outcome: outcome,
			Flagged: flagged,
		}
		m.events = append(m.events, event)
		if len(m.events) > maxErrorEvents {
			m.events = m.events[len(m.events)-maxErrorEvents:]
		}
	}

	if host != "" {
		target := m.targets[host]
		if target == nil && len(m.targets) < maxTrackedTargets {
			target = &targetMetric{Host: host}
			m.targets[host] = target
		}
		if target != nil {
			target.Requests++
			if outcome != "ok" {
				target.Errors++
			}
			if flagged {
				target.Flagged++
			}
			if status > 0 {
				target.LastStatus = status
			}
			target.LastSeen = now
		}
	}
}

// advanceBucket 把桶推进到当前时刻并返回新的切片。
//
// 调用方必须接收返回的切片：append 可能重新分配底层数组，旧指针会悬空。
func advanceBucket(buckets []metricBucket, size time.Duration, limit int, now time.Time) ([]metricBucket, *metricBucket) {
	start := now.Truncate(size)
	if len(buckets) == 0 || !buckets[len(buckets)-1].Start.Equal(start) {
		buckets = append(buckets, metricBucket{Start: start})
		if len(buckets) > limit {
			buckets = buckets[len(buckets)-limit:]
		}
	}
	return buckets, &buckets[len(buckets)-1]
}

// metricRange 描述一次查询：横轴粒度、点数、标签格式。
type metricRange struct {
	Key    string
	Size   time.Duration
	Points int
	// Axis 是横轴标签的 Go 时间格式；Tooltip 用更完整的格式。
	Axis    string
	Tooltip string
}

// metricRanges 是后台可选的跨度。粒度随跨度变粗，点数控制在 36 到 180 之间，
// 既保证曲线形状，又不让前端画上千个点。
var metricRanges = map[string]metricRange{
	"30m": {"30m", time.Minute, 30, "15:04", "01-02 15:04"},
	"1h":  {"1h", time.Minute, 60, "15:04", "01-02 15:04"},
	"6h":  {"6h", 10 * time.Minute, 36, "15:04", "01-02 15:04"},
	"12h": {"12h", 10 * time.Minute, 72, "15:04", "01-02 15:04"},
	"24h": {"24h", 10 * time.Minute, 144, "15:04", "01-02 15:04"},
	"3d":  {"3d", time.Hour, 72, "01-02 15时", "01-02 15:00"},
	"7d":  {"7d", time.Hour, 168, "01-02", "01-02 15:00"},
}

// resolveMetricRange 把查询参数映射到跨度；不认识的值回落到 1 小时。
func resolveMetricRange(key string) metricRange {
	if parsed, ok := metricRanges[key]; ok {
		return parsed
	}
	return metricRanges["1h"]
}

// bucketsFor 返回该跨度对应的桶层。
func (m *metrics) bucketsFor(size time.Duration) []metricBucket {
	if size < 10*time.Minute {
		return m.minuteBuckets
	}
	if size < time.Hour {
		return m.tenBuckets
	}
	return m.hourBuckets
}

func (m *metrics) addLatencyLocked(ms int64) {
	if len(m.latencies) < latencySampleSize {
		m.latencies = append(m.latencies, ms)
		return
	}
	m.latencies[m.latencyPos] = ms
	m.latencyPos = (m.latencyPos + 1) % latencySampleSize
}

type seriesPoint struct {
	Minute string `json:"minute"`
	// At 是 tooltip 用的完整时刻；轴标签受宽度限制，用侵入性更小的格式。
	At       string `json:"at"`
	Requests int    `json:"requests"`
	Errors   int    `json:"errors"`
	Timeouts int    `json:"timeouts"`
	Flagged  int    `json:"flagged"`
	AvgMs    int64  `json:"avgMs"`
	MaxMs    int64  `json:"maxMs"`
	// P50/P95 由桶内直方图估算，用于画分位趋势。
	P50 int64 `json:"p50"`
	P95 int64 `json:"p95"`
}

type latencyStats struct {
	P50   int64 `json:"p50"`
	P95   int64 `json:"p95"`
	Max   int64 `json:"max"`
	Count int   `json:"count"`
}

type targetRow struct {
	Host       string `json:"host"`
	Requests   int64  `json:"requests"`
	Errors     int64  `json:"errors"`
	Flagged    int64  `json:"flagged"`
	LastStatus int    `json:"lastStatus"`
	LastSeen   string `json:"lastSeen"`
}

type metricsSnapshot struct {
	Range      string           `json:"range"`
	Series     []seriesPoint    `json:"series"`
	Events     []errorEvent     `json:"events"`
	Latency    latencyStats     `json:"latency"`
	Outcomes   map[string]int64 `json:"outcomes"`
	Targets    []targetRow      `json:"targets"`
	Flagged    int64            `json:"flagged"`
	FlaggedAt  string           `json:"flaggedAt,omitempty"`
	Suspected  bool             `json:"suspected"`
	StartedAt  string           `json:"startedAt"`
	TotalReqs  int64            `json:"totalRequests"`
	TotalError int64            `json:"totalErrors"`
}

// snapshot 生成后台要的完整视图：按请求跨度输出的时间序列（缺的桶补 0），
// 延时分布，异常分类，以及按目标聚合的健康情况。
func (m *metrics) snapshot(rangeKey string) metricsSnapshot {
	now := time.Now()
	window := resolveMetricRange(rangeKey)
	m.mu.Lock()
	defer m.mu.Unlock()

	source := m.bucketsFor(window.Size)
	byStart := make(map[int64]metricBucket, len(source))
	for _, bucket := range source {
		byStart[bucket.Start.Unix()] = bucket
	}
	series := make([]seriesPoint, 0, window.Points)
	var totalReqs, totalErrors int64
	start := now.Truncate(window.Size).Add(-time.Duration(window.Points-1) * window.Size)
	for i := 0; i < window.Points; i++ {
		moment := start.Add(time.Duration(i) * window.Size)
		bucket := byStart[moment.Unix()]
		point := seriesPoint{
			Minute: moment.Format(window.Axis),
			At:     moment.Format(window.Tooltip),
		}
		if bucket.Requests > 0 {
			point.Requests = bucket.Requests
			point.Errors = bucket.Errors
			point.Timeouts = bucket.Timeouts
			point.Flagged = bucket.Flagged
			point.AvgMs = bucket.LatencySum / int64(bucket.Requests)
			point.MaxMs = bucket.LatencyMax
			point.P50 = bucketPercentile(&bucket, 0.50)
			point.P95 = bucketPercentile(&bucket, 0.95)
		}
		totalReqs += int64(point.Requests)
		totalErrors += int64(point.Errors)
		series = append(series, point)
	}

	outcomes := make(map[string]int64, len(m.outcomes))
	for key, value := range m.outcomes {
		outcomes[key] = value
	}

	targets := make([]targetRow, 0, len(m.targets))
	for _, target := range m.targets {
		targets = append(targets, targetRow{
			Host:       target.Host,
			Requests:   target.Requests,
			Errors:     target.Errors,
			Flagged:    target.Flagged,
			LastStatus: target.LastStatus,
			LastSeen:   target.LastSeen.Format("15:04:05"),
		})
	}
	sort.Slice(targets, func(a, b int) bool { return targets[a].Requests > targets[b].Requests })

	// 「多次需重登」：最近 5 分钟内出现过 3 次及以上登录页/冻结页/403。
	// 这只说明会话反复失效，不表示 IP 被封；主动登录的请求已排除在外。
	var recentFlagged int
	cutoff := now.Add(-5 * time.Minute).Unix()
	for _, bucket := range m.minuteBuckets {
		if bucket.Start.Unix() >= cutoff {
			recentFlagged += bucket.Flagged
		}
	}

	events := make([]errorEvent, len(m.events))
	copy(events, m.events)
	for left, right := 0, len(events)-1; left < right; left, right = left+1, right-1 {
		events[left], events[right] = events[right], events[left]
	}

	snapshot := metricsSnapshot{
		Range:      window.Key,
		Series:     series,
		Events:     events,
		Latency:    m.latencyLocked(),
		Outcomes:   outcomes,
		Targets:    targets,
		Flagged:    m.flagged,
		Suspected:  recentFlagged >= 3,
		StartedAt:  m.startedAt.Format("2006-01-02 15:04:05"),
		TotalReqs:  totalReqs,
		TotalError: totalErrors,
	}
	if !m.flaggedAt.IsZero() {
		snapshot.FlaggedAt = m.flaggedAt.Format("2006-01-02 15:04:05")
	}
	return snapshot
}

// trimPath 把路径压到能看懂的长度；query 在调用方已被排除。
func trimPath(path string) string {
	if path == "" {
		return "/"
	}
	const limit = 64
	if len(path) > limit {
		return path[:limit] + "…"
	}
	return path
}

func (m *metrics) latencyLocked() latencyStats {
	count := len(m.latencies)
	if count == 0 {
		return latencyStats{}
	}
	values := make([]int64, count)
	copy(values, m.latencies)
	sort.Slice(values, func(a, b int) bool { return values[a] < values[b] })
	percentile := func(p float64) int64 {
		index := int(float64(count-1) * p)
		return values[index]
	}
	return latencyStats{
		P50:   percentile(0.50),
		P95:   percentile(0.95),
		Max:   values[count-1],
		Count: count,
	}
}

// 冻结页是唯一的「被拦截」证据：教务会在页面上写「冻结」「拦截」并附出口 IP。
// 编码两种都认：教务的老页面是 GBK，新网关可能是 UTF-8。
var (
	gbkFreeze   = []byte{0xB6, 0xB3, 0xBD, 0xE1} // 冻结
	gbkBlock    = []byte{0xC0, 0xB9, 0xBD, 0xD8} // 拦截
	utf8Freeze  = []byte("冻结")
	utf8Block   = []byte("拦截")
	ipv4Pattern = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
)

// detectFrozenPage 只认冻结页：同时出现「冻结」或「拦截」以及一个 IPv4 地址。
// 403/429、登录页都不算——那些是会话问题，不是风控。
func detectFrozenPage(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	if len(body) > 512*1024 {
		body = body[:512*1024]
	}
	if !ipv4Pattern.Match(body) {
		return false
	}
	return bytes.Contains(body, gbkFreeze) || bytes.Contains(body, utf8Freeze) ||
		bytes.Contains(body, gbkBlock) || bytes.Contains(body, utf8Block)
}

// isLoginPageHTML 判断响应是不是登录页（会话失效时会跳到这里）。
func isLoginPageHTML(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	if len(body) > 512*1024 {
		body = body[:512*1024]
	}
	return bytes.Contains(body, []byte("pwdEncryptSalt")) ||
		bytes.Contains(body, []byte("authserver/login"))
}

// isAuthserverTarget 判断目标是不是 CAS 自己的登录接口：
// 主动登录时落在这里是正常的，不能算会话失效。
func isAuthserverTarget(target *url.URL) bool {
	if target == nil {
		return false
	}
	host := strings.ToLower(target.Hostname())
	if host != "ids.njust.edu.cn" {
		return false
	}
	return strings.Contains(strings.ToLower(target.Path), "/authserver/")
}
