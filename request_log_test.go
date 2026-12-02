package main

import (
	"fmt"
	"testing"
)

func TestRequestLogKeepsNewest(t *testing.T) {
	log := newRequestLog()
	for i := 0; i < requestLogLimit+50; i++ {
		log.add(requestRecord{At: fmt.Sprintf("%d", i), Host: "ids.njust.edu.cn"})
	}

	latest := log.latest(30)
	if len(latest) != 30 {
		t.Fatalf("条数 = %d，期望 30", len(latest))
	}
	if latest[0].At != fmt.Sprintf("%d", requestLogLimit+49) {
		t.Fatalf("最新一条 = %s", latest[0].At)
	}
	if latest[29].At != fmt.Sprintf("%d", requestLogLimit+20) {
		t.Fatalf("第 30 条 = %s", latest[29].At)
	}

	if len(log.latest(0)) != requestLogLimit {
		t.Fatalf("全量条数应被限制在 %d", requestLogLimit)
	}
}
