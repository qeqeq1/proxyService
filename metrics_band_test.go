package main

import (
	"testing"
	"time"
)

func TestLatencyBandBoundaries(t *testing.T) {
	cases := map[int64]int{
		0:     0,
		19:    0,
		20:    1,
		99:    4, // 落 [80,100)
		100:   5, // 100 落在 [100,150)
		399:   8,
		15000: latencyBandCount - 1,
		99999: latencyBandCount - 1,
	}
	for millis, want := range cases {
		if got := latencyBand(millis); got != want {
			t.Errorf("latencyBand(%d) = %d，期望 %d", millis, got, want)
		}
	}
}

func TestBucketPercentileFromHistogram(t *testing.T) {
	bucket := &metricBucket{LatencyMax: 420}
	// 十次 30ms（落在 [20,40)），一次 400ms（落在 [400,600)）。
	bucket.Lat[latencyBand(30)] = 10
	bucket.Lat[latencyBand(400)] = 1

	if got := bucketPercentile(bucket, 0.5); got != 30 {
		t.Errorf("p50 = %d，期望 30（档中点）", got)
	}
	// 目标序号 11 落在第二档，取 [400,600) 的中点。
	if got := bucketPercentile(bucket, 0.95); got != 500 {
		t.Errorf("p95 = %d，期望 500", got)
	}
}

func TestBucketPercentileEmptyAndOpenEnded(t *testing.T) {
	if got := bucketPercentile(&metricBucket{}, 0.5); got != 0 {
		t.Errorf("空桶分位 = %d，期望 0", got)
	}

	open := &metricBucket{LatencyMax: 23456}
	open.Lat[latencyBandCount-1] = 4
	// 最高一档没有上界，只能用实测最大值。
	if got := bucketPercentile(open, 0.95); got != 23456 {
		t.Errorf("末档分位 = %d，期望实测最大值 23456", got)
	}
}

// 每次请求都要同时计入三层桶的直方图，漏一层趋势图就会缺一档数据。
func TestObserveFillsAllBucketHistograms(t *testing.T) {
	metrics := newMetrics()
	metrics.observe("ok", "", "bkjw.njust.edu.cn", "/njlgdx/xskb", "n1", 200, "", 150*time.Millisecond, false)

	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	for name, bucket := range map[string]metricBucket{
		"minute": metrics.minuteBuckets[len(metrics.minuteBuckets)-1],
		"ten":    metrics.tenBuckets[len(metrics.tenBuckets)-1],
		"hour":   metrics.hourBuckets[len(metrics.hourBuckets)-1],
	} {
		if bucket.Lat[latencyBand(150)] != 1 {
			t.Errorf("%s 层直方图没有记录 150ms: %v", name, bucket.Lat)
		}
	}
}
