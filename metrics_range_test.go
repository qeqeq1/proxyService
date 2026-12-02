package main

import (
	"testing"
	"time"
)

// 每个跨度返回的点数固定，粒度随跨度变粗；最后一次请求必须落在最后一个点。
func TestMetricsSnapshotRanges(t *testing.T) {
	metrics := newMetrics()
	metrics.observe("ok", "", "bkjw.njust.edu.cn", "/njlgdx/xskb/xskb_list.do", "", 200, "", 12*time.Millisecond, false)

	cases := []struct {
		key    string
		points int
	}{
		{"30m", 30},
		{"1h", 60},
		{"6h", 36},
		{"12h", 72},
		{"24h", 144},
		{"3d", 72},
		{"7d", 168},
	}

	for _, item := range cases {
		snapshot := metrics.snapshot(item.key)
		if snapshot.Range != item.key {
			t.Errorf("%s: range = %q", item.key, snapshot.Range)
		}
		if len(snapshot.Series) != item.points {
			t.Errorf("%s: points = %d, want %d", item.key, len(snapshot.Series), item.points)
		}
		last := snapshot.Series[len(snapshot.Series)-1]
		if last.Requests != 1 {
			t.Errorf("%s: last point requests = %d, want 1", item.key, last.Requests)
		}
		if last.At == "" {
			t.Errorf("%s: tooltip 时刻为空", item.key)
		}
	}
}

func TestMetricsSnapshotUnknownRangeFallsBack(t *testing.T) {
	metrics := newMetrics()
	snapshot := metrics.snapshot("bogus")
	if snapshot.Range != "1h" || len(snapshot.Series) != 60 {
		t.Fatalf("range = %q points = %d, want 1h/60", snapshot.Range, len(snapshot.Series))
	}
}

// 一次请求要同时进入三层桶，否则切换跨度后近端数据会缺口。
func TestMetricsFeedsAllBuckets(t *testing.T) {
	metrics := newMetrics()
	metrics.observe("ok", "", "ids.njust.edu.cn", "/authserver/login", "", 200, "", 5*time.Millisecond, false)

	metrics.mu.Lock()
	defer metrics.mu.Unlock()

	if len(metrics.minuteBuckets) != 1 || metrics.minuteBuckets[0].Requests != 1 {
		t.Fatalf("minute buckets = %+v", metrics.minuteBuckets)
	}
	if len(metrics.tenBuckets) != 1 || metrics.tenBuckets[0].Requests != 1 {
		t.Fatalf("ten-minute buckets = %+v", metrics.tenBuckets)
	}
	if len(metrics.hourBuckets) != 1 || metrics.hourBuckets[0].Requests != 1 {
		t.Fatalf("hour buckets = %+v", metrics.hourBuckets)
	}
}

// 桶数量超过上限时要截断，不能无限增长。
func TestAdvanceBucketTrims(t *testing.T) {
	var buckets []metricBucket
	base := time.Date(2026, 12, 2, 3, 0, 0, 0, time.Local)
	for index := 0; index < 10; index++ {
		buckets, _ = advanceBucket(buckets, time.Minute, 3, base.Add(time.Duration(index)*time.Minute))
	}
	if len(buckets) != 3 {
		t.Fatalf("buckets = %d, want 3", len(buckets))
	}
	// 保留的应该是最近三分钟。
	want := base.Add(9 * time.Minute)
	if !buckets[len(buckets)-1].Start.Equal(want) {
		t.Fatalf("last bucket = %v, want %v", buckets[len(buckets)-1].Start, want)
	}
}
