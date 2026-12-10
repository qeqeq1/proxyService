package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// IP 属地查询。
//
// 走 pconline 的网页接口。两个坑：
//  1. 响应是 GBK，直接 json 解析会得到乱码；
//  2. 境外地址的 pro/city 为空、err 为 noprovince，完整描述只在 addr 里，
//     且 addr 前面带一个空格。
//
// 节点表每 5 秒刷新一次，不能让每次刷新都去外面查一遍，所以结果按 IP 缓存：
// 成功留一天，失败留十分钟（接口抽风时不要变成每轮都打）。
type geoResolver struct {
	mu      sync.Mutex
	items   map[string]geoItem
	pending map[string]bool
	slots   chan struct{}
	client  *http.Client
}

type geoItem struct {
	text  string
	fresh bool
	at    time.Time
}

const (
	geoEndpoint = "https://whois.pconline.com.cn/ipJson.jsp"
	geoTTL      = 24 * time.Hour
	geoFailTTL  = 10 * time.Minute
	geoMaxRunes = 40
	geoWorkers  = 2
)

// pconlineGeo 是 ipJson.jsp 的字段子集。其余字段（cityCode、ip 等）用不上。
type pconlineGeo struct {
	Pro    string `json:"pro"`
	City   string `json:"city"`
	Region string `json:"region"`
	Addr   string `json:"addr"`
	Err    string `json:"err"`
}

var adminGeo = newGeoResolver()

func newGeoResolver() *geoResolver {
	return &geoResolver{
		items:   make(map[string]geoItem),
		pending: make(map[string]bool),
		slots:   make(chan struct{}, geoWorkers),
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

// lookup 只读缓存，缺了就丢一个后台任务去查。
//
// 不做同步查询：节点表是热路径，宁可第一轮返回空、下一轮补上，也不要让
// 一次外部接口超时把后台页面卡住五秒。
func (g *geoResolver) lookup(ip string) string {
	ip = strings.TrimSpace(ip)
	if !publicIPv4(ip) {
		return ""
	}

	g.mu.Lock()
	item, seen := g.items[ip]
	ttl := geoTTL
	if !item.fresh {
		ttl = geoFailTTL
	}
	// 过期的旧值照常返回，同时触发一次刷新，页面上不会出现空白闪烁。
	if (!seen || time.Since(item.at) > ttl) && !g.pending[ip] {
		g.pending[ip] = true
		go g.refresh(ip)
	}
	g.mu.Unlock()

	if seen {
		return item.text
	}
	return ""
}

func (g *geoResolver) refresh(ip string) {
	g.slots <- struct{}{}
	defer func() { <-g.slots }()

	text, ok := g.query(ip)

	g.mu.Lock()
	g.items[ip] = geoItem{text: text, fresh: ok, at: time.Now()}
	delete(g.pending, ip)
	g.mu.Unlock()
}

func (g *geoResolver) query(ip string) (string, bool) {
	endpoint := geoEndpoint + "?ip=" + url.QueryEscape(ip) + "&json=true"
	request, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return "", false
	}
	// 不带 UA 时接口会回一段 JS 而不是 JSON。
	request.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	request.Header.Set("Referer", "https://whois.pconline.com.cn/")

	response, err := g.client.Do(request)
	if err != nil {
		return "", false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8*1024))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return parseGeoBody(raw)
}

// parseGeoBody 把接口返回的字节解析成一行属地。
//
// 接口目前一律 GBK，但按合法 UTF-8 先放行，免得接口哪天改了编码反而全乱码。
func parseGeoBody(raw []byte) (string, bool) {
	body := raw
	if !utf8.Valid(raw) {
		decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw)
		if err != nil {
			return "", false
		}
		body = decoded
	}

	var payload pconlineGeo
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", false
	}
	label := geoLabel(payload)
	if label == "" {
		return "", false
	}
	return label, true
}

// geoLabel 把字段拼成一行属地。
//
// 境内：省市可能重名（北京市/北京市），重复的只留一次。
// 境外：pro 为空且 err=noprovince，只能取 addr。
func geoLabel(payload pconlineGeo) string {
	if strings.TrimSpace(payload.Err) != "" {
		return clipRunes(strings.TrimSpace(payload.Addr), geoMaxRunes)
	}

	parts := make([]string, 0, 3)
	for _, value := range []string{payload.Pro, payload.City, payload.Region} {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(parts) > 0 && parts[len(parts)-1] == value {
			continue
		}
		parts = append(parts, value)
	}
	return clipRunes(strings.Join(parts, ""), geoMaxRunes)
}

func clipRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit]) + "…"
}

// publicIPv4 只放行公网 IPv4。回环、内网、链路本地地址查了也没有意义。
func publicIPv4(text string) bool {
	ip := net.ParseIP(text)
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
}
