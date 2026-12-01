package main

import (
	"context"
	"testing"
	"time"
)

// 提高限速后，同一窗口内原本被拒的请求应当放行。
func TestLimiterUpdateTakesEffect(t *testing.T) {
	limiter := newLimiter(1, 4)
	if ok, _ := limiter.allow("s1"); !ok {
		t.Fatal("第一个请求应当放行")
	}
	if ok, _ := limiter.allow("s1"); ok {
		t.Fatal("1 次/分 的窗口内第二个请求应当被拒")
	}

	limiter.update(100, 4)
	if ok, _ := limiter.allow("s1"); !ok {
		t.Fatal("把上限提到 100 后，同一窗口应放行")
	}

	perMinute, maxInFlight := limiter.settings()
	if perMinute != 100 || maxInFlight != 4 {
		t.Fatalf("settings = %d/%d, want 100/4", perMinute, maxInFlight)
	}
}

// 把速率改成 0 表示关闭该层限流，等待必须立即返回。
func TestQueueLimiterDisableByUpdate(t *testing.T) {
	limiter := newQueueLimiter(1, 1, time.Second)
	limiter.update(0, 1, time.Second)

	started := time.Now()
	if err := limiter.Wait(context.Background(), "k", 0, 0); err != nil {
		t.Fatalf("关闭限流后不应报错: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("关闭限流后仍然等待了 %s", elapsed)
	}
}

// 排队上限可以热改，新值从下一次等待开始生效。
func TestQueueLimiterUpdateMaxWait(t *testing.T) {
	limiter := newQueueLimiter(1, 1, 5*time.Second)
	limiter.update(1, 1, 50*time.Millisecond)

	// 先把唯一的令牌消耗掉。
	if err := limiter.Wait(context.Background(), "k", 0, 0); err != nil {
		t.Fatal(err)
	}
	// 第二次需要等令牌补充，上限 50ms 会先到。
	started := time.Now()
	err := limiter.Wait(context.Background(), "k", 0, 0)
	elapsed := time.Since(started)
	if err == nil {
		t.Fatal("令牌不足且超过排队上限时应当超时")
	}
	if elapsed > time.Second {
		t.Fatalf("排队上限没有生效，等了 %s", elapsed)
	}
}
