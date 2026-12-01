package main

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// errQueueTimeout 表示排队等待超过上限。
//
// 与"丢弃"的区别：请求在队列里等过一段时间，只是在超时前没轮到，属于可重试失败。
var errQueueTimeout = errors.New("排队时间过长，请重试")

// queueLimiter 是按 key 的令牌桶，超出速率时**阻塞等待**而不是直接拒绝。
//
// 为什么不用固定窗口计数：窗口边界会出现瞬时双倍放行；令牌桶按时间平滑补充，
// 更适合"每秒 N 个"这种上游能容忍的速率。
//
// key 的语义由调用方决定：学号、节点 ID 都行。每个 key 独立桶，互不影响。
type queueLimiter struct {
	rate    float64 // 每秒补充的令牌数
	burst   float64 // 桶容量，允许的瞬时突发
	maxWait time.Duration

	mu      sync.Mutex
	buckets map[string]*queueBucket
	lastGC  time.Time

	passed  atomic.Int64
	waited  atomic.Int64
	dropped atomic.Int64
}

type queueBucket struct {
	tokens float64
	last   time.Time
}

func newQueueLimiter(perSecond, burst int, maxWait time.Duration) *queueLimiter {
	if perSecond <= 0 {
		return nil
	}
	if burst <= 0 {
		burst = perSecond
	}
	return &queueLimiter{
		rate:    float64(perSecond),
		burst:   float64(burst),
		maxWait: maxWait,
		buckets: make(map[string]*queueBucket),
		lastGC:  time.Now(),
	}
}

// Wait 取一个令牌，取不到就等到有为止；等待超过 maxWait 返回 errQueueTimeout。
func (l *queueLimiter) Wait(ctx context.Context, key string, rate, burst float64) error {
	if l == nil {
		return nil
	}
	if rate <= 0 {
		rate = l.rate
	}
	if burst <= 0 {
		burst = l.burst
	}

	started := time.Now()
	deadline := started.Add(l.maxWait)

	for {
		l.mu.Lock()
		now := time.Now()
		bucket := l.buckets[key]
		if bucket == nil {
			bucket = &queueBucket{tokens: burst, last: now}
			l.buckets[key] = bucket
		}
		elapsed := now.Sub(bucket.last).Seconds()
		if elapsed > 0 {
			bucket.tokens = math.Min(burst, bucket.tokens+elapsed*rate)
			bucket.last = now
		}

		if bucket.tokens >= 1 {
			bucket.tokens--
			l.mu.Unlock()
			l.passed.Add(1)
			if time.Since(started) > 50*time.Millisecond {
				l.waited.Add(1)
			}
			return nil
		}

		need := time.Duration((1 - bucket.tokens) / rate * float64(time.Second))
		l.mu.Unlock()

		if time.Now().Add(need).After(deadline) {
			l.dropped.Add(1)
			return errQueueTimeout
		}

		timer := time.NewTimer(need)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

// gc 清理长时间没用的桶，避免学号/节点数量增长后 map 只增不减。
func (l *queueLimiter) gc(now time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastGC) < 10*time.Minute {
		return
	}
	l.lastGC = now
	for key, bucket := range l.buckets {
		if now.Sub(bucket.last) > 10*time.Minute {
			delete(l.buckets, key)
		}
	}
}

type queueLimiterStats struct {
	RatePerSecond int   `json:"ratePerSecond"`
	Burst         int   `json:"burst"`
	MaxWaitMS     int64 `json:"maxWaitMs"`
	Passed        int64 `json:"passed"`
	Waited        int64 `json:"waited"`
	Dropped       int64 `json:"dropped"`
	Keys          int   `json:"keys"`
}

func (l *queueLimiter) stats() queueLimiterStats {
	if l == nil {
		return queueLimiterStats{}
	}
	l.mu.Lock()
	keys := len(l.buckets)
	l.mu.Unlock()
	return queueLimiterStats{
		RatePerSecond: int(l.rate),
		Burst:         int(l.burst),
		MaxWaitMS:     l.maxWait.Milliseconds(),
		Passed:        l.passed.Load(),
		Waited:        l.waited.Load(),
		Dropped:       l.dropped.Load(),
		Keys:          keys,
	}
}
