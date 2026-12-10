package main

import (
	"path/filepath"
	"testing"
	"time"
)

// 图表数据直接来自 request_log，这里用真实 SQLite 跑一遍聚合，
// 重点验证状态码分档口径与本机（node 为空）的合并。
func TestBuildInsightsAggregatesRequestLog(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	writer := newRequestLogWriter(config)
	defer writer.close()

	now := time.Now()
	writer.insert([]requestLogEntry{
		{At: now, Record: requestRecord{Account: "924101", Host: "bkjw.njust.edu.cn", Path: "/a", Node: "tencent2", Status: 200, Millis: 100, Outcome: "ok"}},
		{At: now, Record: requestRecord{Account: "924101", Host: "bkjw.njust.edu.cn", Path: "/b", Node: "tencent2", Status: 200, Millis: 300, Outcome: "ok"}},
		{At: now, Record: requestRecord{Account: "924102", Host: "ids.njust.edu.cn", Path: "/c", Node: "armstick-1", Status: 500, Millis: 900, Outcome: "upstream_5xx", Error: "boom"}},
		{At: now, Record: requestRecord{Account: "924103", Host: "bkjw.njust.edu.cn", Path: "/d", Status: 0, Millis: 6000, Outcome: "upstream_error"}},
	})

	server := &proxyServer{config: config}
	snapshot := server.buildInsights("1h")

	if snapshot.Range != "1h" || snapshot.Since == "" {
		t.Fatalf("档位信息缺失: %+v", snapshot)
	}
	if snapshot.Total != 4 {
		t.Fatalf("请求总数 = %d，期望 4", snapshot.Total)
	}

	// 出口维度：本机（node 为空）合并成一条，并且排在第一位。
	if len(snapshot.Nodes) != 3 {
		t.Fatalf("出口节点数 = %d，期望 3: %+v", len(snapshot.Nodes), snapshot.Nodes)
	}
	if snapshot.Nodes[0].Key != "tencent2" || snapshot.Nodes[0].Count != 2 {
		t.Fatalf("出口排序或计数不对: %+v", snapshot.Nodes)
	}
	for _, row := range snapshot.Nodes {
		if row.Key == "local" && (row.Label != "本机直连" || row.Count != 1) {
			t.Fatalf("本机出口: %+v", row)
		}
	}

	// 状态码分档：200/200/500/0。
	statusCount := map[string]int64{}
	for _, row := range snapshot.Statuses {
		statusCount[row.Key] = row.Count
	}
	if statusCount["2xx"] != 2 || statusCount["5xx"] != 1 || statusCount["none"] != 1 {
		t.Fatalf("状态码分档: %+v", snapshot.Statuses)
	}

	// 异常原因只列非 ok。
	outcomeCount := map[string]int64{}
	for _, row := range snapshot.Outcomes {
		if row.Key == "ok" {
			t.Fatalf("异常原因里不该出现 ok: %+v", snapshot.Outcomes)
		}
		outcomeCount[row.Key] = row.Count
	}
	if outcomeCount["upstream_5xx"] != 1 || outcomeCount["upstream_error"] != 1 {
		t.Fatalf("异常原因: %+v", snapshot.Outcomes)
	}

	// TopN 维度。
	if len(snapshot.Accounts) != 3 || snapshot.Accounts[0].Key != "924101" || snapshot.Accounts[0].Count != 2 {
		t.Fatalf("学号 TopN: %+v", snapshot.Accounts)
	}
	if len(snapshot.Hosts) != 2 || snapshot.Hosts[0].Key != "bkjw.njust.edu.cn" || snapshot.Hosts[0].Count != 3 {
		t.Fatalf("目标 TopN: %+v", snapshot.Hosts)
	}
	if snapshot.Hosts[0].Errors != 1 || snapshot.Hosts[0].MaxMs != 6000 {
		t.Fatalf("目标维度异常数与最大延时: %+v", snapshot.Hosts[0])
	}
}

// 档位边界之外的行不该被算进来。
func TestBuildInsightsSkipsOutOfRangeRows(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	writer := newRequestLogWriter(config)
	defer writer.close()

	writer.insert([]requestLogEntry{
		{At: time.Now().AddDate(0, 0, -3), Record: requestRecord{Account: "924101", Host: "bkjw.njust.edu.cn", Path: "/old", Status: 200, Millis: 10, Outcome: "ok"}},
	})

	server := &proxyServer{config: config}
	snapshot := server.buildInsights("1h")
	if snapshot.Total != 0 || len(snapshot.Nodes) != 0 {
		t.Fatalf("3 天前的记录不该进 1 小时档: %+v", snapshot)
	}
}
