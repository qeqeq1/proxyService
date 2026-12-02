package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 发布目录里的包必须按节点架构分发，不能把 amd64 的包推给 arm64 节点。
func TestAgentUpdatePicksArch(t *testing.T) {
	dir := t.TempDir()
	manifest := map[string]any{
		"version": "v9.9.9",
		"assets": []map[string]string{
			{"name": "njust-proxy-linux-amd64", "sha256": "sha-amd64", "signature": "sig-amd64"},
			{"name": "njust-proxy-linux-arm64", "sha256": "sha-arm64", "signature": "sig-arm64"},
			{"name": "njust-proxy-windows-amd64.exe", "sha256": "sha-win", "signature": "sig-win"},
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update-manifest.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"njust-proxy-linux-amd64", "njust-proxy-linux-arm64"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("binary"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	server := &proxyServer{}
	if err := server.loadAgentRelease(dir); err != nil {
		t.Fatalf("加载发布目录失败: %v", err)
	}
	if server.agentAssetsVersion != "v9.9.9" {
		t.Fatalf("版本 = %s", server.agentAssetsVersion)
	}

	// 没上报架构的旧 agent 不推，避免装错平台。
	if update := server.agentUpdateFor("v0.0.1", ""); update != nil {
		t.Fatalf("缺少架构时不应下发：%+v", update)
	}

	amd := server.agentUpdateFor("v0.0.1", "amd64")
	if amd == nil || amd.SHA256 != "sha-amd64" || !strings.Contains(amd.URL, "arch=amd64") {
		t.Fatalf("amd64 指令不对：%+v", amd)
	}

	arm := server.agentUpdateFor("v0.0.1", "arm64")
	if arm == nil || arm.SHA256 != "sha-arm64" || !strings.Contains(arm.URL, "arch=arm64") {
		t.Fatalf("arm64 指令不对：%+v", arm)
	}

	// 已经是最新版本时不重复下发。
	if update := server.agentUpdateFor("v9.9.9", "arm64"); update != nil {
		t.Fatal("版本一致时不应下发")
	}
}
