package main

import (
	"path/filepath"
	"testing"
)

// 一次提交里有非法字段时，任何一项都不能落库，否则界面报失败但状态已改了一半。
func TestSaveRuntimeSettingsIsAtomic(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	server := &proxyServer{config: config}
	rate := 50
	bad := -1
	if err := server.saveRuntimeSettings(runtimeSettingsRequest{RateLimit: &rate, MaxInFlight: &bad}); err == nil {
		t.Fatal("非法并发上限应该报错")
	}
	if got := config.setting("rate_limit_per_minute", ""); got != "" {
		t.Fatalf("校验失败时不应写入任何项，实际 rate_limit_per_minute=%q", got)
	}

	// 全部合法时才一起生效。
	good := 64
	if err := server.saveRuntimeSettings(runtimeSettingsRequest{RateLimit: &rate, MaxInFlight: &good}); err != nil {
		t.Fatalf("合法参数保存失败: %v", err)
	}
	if got := config.setting("rate_limit_per_minute", ""); got != "50" {
		t.Fatalf("rate_limit_per_minute = %q，期望 50", got)
	}
	if got := config.setting("max_in_flight", ""); got != "64" {
		t.Fatalf("max_in_flight = %q，期望 64", got)
	}
}
