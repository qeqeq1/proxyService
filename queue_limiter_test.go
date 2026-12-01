package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestQueueLimiterWaitsInsteadOfFailing(t *testing.T) {
	limiter := newQueueLimiter(20, 1, 2*time.Second) // 每 50ms 一个令牌
	started := time.Now()
	for i := 0; i < 4; i++ {
		if err := limiter.Wait(context.Background(), "std-1", 0, 0); err != nil {
			t.Fatalf("wait %d: %v", i, err)
		}
	}
	if elapsed := time.Since(started); elapsed < 100*time.Millisecond {
		t.Fatalf("expected queuing, took %v", elapsed)
	}
	if limiter.stats().Waited == 0 {
		t.Fatal("waited counter should be non-zero")
	}
}

func TestQueueLimiterTimeout(t *testing.T) {
	limiter := newQueueLimiter(1, 1, 100*time.Millisecond)
	if err := limiter.Wait(context.Background(), "std-2", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := limiter.Wait(context.Background(), "std-2", 0, 0); !errors.Is(err, errQueueTimeout) {
		t.Fatalf("second wait = %v, want errQueueTimeout", err)
	}
}

func TestQueueLimiterKeysAreIndependent(t *testing.T) {
	limiter := newQueueLimiter(1, 1, time.Second)
	if err := limiter.Wait(context.Background(), "a", 0, 0); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := limiter.Wait(context.Background(), "b", 0, 0); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 50*time.Millisecond {
		t.Fatalf("different keys must not block each other, took %v", elapsed)
	}
}

func TestQueueLimiterDisabled(t *testing.T) {
	var limiter *queueLimiter
	if err := limiter.Wait(context.Background(), "x", 0, 0); err != nil {
		t.Fatal("nil limiter must be a no-op")
	}
}
