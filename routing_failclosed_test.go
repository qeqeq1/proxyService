package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFreezeBackoff(t *testing.T) {
	cases := []struct {
		streak int
		want   time.Duration
	}{
		{1, 5 * time.Minute},
		{2, 10 * time.Minute},
		{3, 20 * time.Minute},
		{5, 80 * time.Minute},
		{6, 2 * time.Hour},
		{9, 2 * time.Hour},
	}
	for _, item := range cases {
		if got := freezeBackoff(item.streak); got != item.want {
			t.Fatalf("streak %d -> %s，期望 %s", item.streak, got, item.want)
		}
	}
}

func TestFreezeStreakEscalatesAndResets(t *testing.T) {
	node := newNode("a", "token")
	now := time.Now()

	node.freeze(now, "")
	if node.FreezeStreak != 1 || node.DrainUntil.Sub(now) != 5*time.Minute {
		t.Fatalf("第一次冻结：streak=%d 冷却=%s", node.FreezeStreak, node.DrainUntil.Sub(now))
	}

	node.freeze(now.Add(time.Minute), "")
	if node.FreezeStreak != 2 {
		t.Fatalf("连续冻结未累加：%d", node.FreezeStreak)
	}

	// 隔了很久再冻，说明上一轮封禁已过，重新从最短冷却开始。
	later := now.Add(3 * time.Hour)
	node.freeze(later, "")
	if node.FreezeStreak != 1 {
		t.Fatalf("间隔超过一小时应重置，得到 %d", node.FreezeStreak)
	}
}

// 多出口开着但没有可用节点时，必须直接失败，不能退回本机出口。
func TestRoutingFailsClosedWithoutNode(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	server := &proxyServer{nodes: newNodeRegistry()}
	server.multiExit.Store(true)
	server.failClosed.Store(true)

	transport := &routingTransport{owner: server, direct: http.DefaultTransport}
	request, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(request); !errors.Is(err, errNoExitNode) {
		t.Fatalf("err = %v，期望 errNoExitNode", err)
	}

	// 关掉开关后应当退回直连，能正常拿到响应。
	server.failClosed.Store(false)
	request, _ = http.NewRequest(http.MethodGet, upstream.URL, nil)
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatalf("关闭 fail-closed 后仍失败: %v", err)
	}
	response.Body.Close()
}
