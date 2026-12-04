package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRequestLogPersistsAndFilters(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	writer := newRequestLogWriter(config)
	defer writer.close()

	now := time.Now()
	writer.insert([]requestLogEntry{
		{At: now, Record: requestRecord{Account: "924101", Host: "bkjw.njust.edu.cn", Path: "/njlgdx/xskb", Node: "n1", Status: 200, Millis: 12, Outcome: "ok"}},
		{At: now, Record: requestRecord{Account: "924102", Host: "ids.njust.edu.cn", Path: "/authserver/login", Status: 0, Millis: 6000, Outcome: "upstream_error", Error: "i/o timeout"}},
	})

	server := &proxyServer{config: config}

	if rows := server.queryRequestLog(requestLogFilter{}); len(rows) != 2 {
		t.Fatalf("全量 = %d，期望 2", len(rows))
	}
	if rows := server.queryRequestLog(requestLogFilter{Keyword: "924101"}); len(rows) != 1 || rows[0].Node != "n1" {
		t.Fatalf("按学号过滤失败: %+v", rows)
	}
	if rows := server.queryRequestLog(requestLogFilter{Keyword: "timeout"}); len(rows) != 1 {
		t.Fatalf("按错误文本过滤失败: %+v", rows)
	}
	if rows := server.queryRequestLog(requestLogFilter{Node: "本机"}); len(rows) != 1 || rows[0].Status != 0 {
		t.Fatalf("本机过滤失败: %+v", rows)
	}
	if rows := server.queryRequestLog(requestLogFilter{Status: "5xx"}); len(rows) != 0 {
		t.Fatalf("5xx 过滤应为空: %+v", rows)
	}
	if rows := server.queryRequestLog(requestLogFilter{Status: "none"}); len(rows) != 1 {
		t.Fatalf("无状态过滤失败: %+v", rows)
	}
	// 时间只保留时分秒，日期由落盘时补齐。
	if got := server.queryRequestLog(requestLogFilter{})[0].At; len(got) != 8 {
		t.Fatalf("At = %q，期望时分秒", got)
	}
}
