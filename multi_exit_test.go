package main

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 开关关闭时 agent 照常上线，但领不到任务，只收到心跳。
func TestAgentPollDisabledWhenMultiExitOff(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("n1", "tok", "v0.1.8", ""); err != nil {
		t.Fatal(err)
	}
	server := &proxyServer{nodes: registry, agentToken: "tok", pollWait: 20 * time.Millisecond}
	server.multiExit.Store(false)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/__agent__/poll", strings.NewReader(
		`{"nodeId":"n1","token":"tok","version":"v0.1.8"}`))
	server.handleAgentPoll(recorder, request)

	if recorder.Code != 200 {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"disabled":true`) {
		t.Fatalf("关闭时应当返回 disabled，实际 %s", body)
	}
	if strings.Contains(body, `"task"`) {
		t.Fatalf("关闭时不应派发任务，实际 %s", body)
	}
}

// 关闭状态下也不能秒回：agent 拿到响应就再问一次，秒回等于让它空转。
func TestAgentPollDisabledStillWaits(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("n1", "tok", "v0.1.8", ""); err != nil {
		t.Fatal(err)
	}
	const wait = 150 * time.Millisecond
	server := &proxyServer{nodes: registry, agentToken: "tok", pollWait: wait}
	server.multiExit.Store(false)

	started := time.Now()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/__agent__/poll", strings.NewReader(
		`{"nodeId":"n1","token":"tok","version":"v0.1.8"}`))
	server.handleAgentPoll(recorder, request)
	elapsed := time.Since(started)

	if elapsed < wait {
		t.Fatalf("关闭状态下等了 %s，应当至少挂住 %s", elapsed, wait)
	}
	if !strings.Contains(recorder.Body.String(), `"disabled":true`) {
		t.Fatalf("响应应带 disabled，实际 %s", recorder.Body.String())
	}
}

// 关闭状态要能写入配置库，重启后仍然保持关闭。
func TestMultiExitPersistsInConfig(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	if config.settingBool("multi_exit_enabled", false) {
		t.Fatal("默认应当是关闭")
	}
	if err := config.setSetting("multi_exit_enabled", boolText(true)); err != nil {
		t.Fatal(err)
	}
	if !config.settingBool("multi_exit_enabled", false) {
		t.Fatal("写入 1 后应当读回 true")
	}
	if err := config.setSetting("multi_exit_enabled", boolText(false)); err != nil {
		t.Fatal(err)
	}
	if config.settingBool("multi_exit_enabled", true) {
		t.Fatal("写入 0 后应当读回 false")
	}
}

// settingBool 要能识别常见写法，未知值回落默认。
func TestSettingBoolParsing(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	cases := map[string]bool{
		"1": true, "true": true, "on": true, "yes": true, "TRUE": true,
		"0": false, "false": false, "off": false, "no": false, "": false,
	}
	for raw, want := range cases {
		config.setSetting("k", raw)
		if got := config.settingBool("k", false); got != want {
			t.Errorf("settingBool(%q) = %v, want %v", raw, got, want)
		}
	}
}

// 节点在后台创建、命令行没有令牌时，也必须允许开启多出口。
func TestHasNodeCredentialWithDirectory(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	directory := newNodeDirectory(config)
	server := &proxyServer{nodeDir: directory}
	if server.hasNodeCredential() {
		t.Fatal("空目录不应认为有凭据")
	}

	if _, err := directory.Create("bj-1", "测试", ""); err != nil {
		t.Fatal(err)
	}
	if !server.hasNodeCredential() {
		t.Fatal("登记过节点后应当认为有凭据")
	}
}

// 共享令牌与按节点令牌同样满足条件。
func TestHasNodeCredentialWithTokens(t *testing.T) {
	shared := &proxyServer{agentToken: "shared"}
	if !shared.hasNodeCredential() {
		t.Fatal("共享令牌应满足条件")
	}
	perNode := &proxyServer{nodeTokens: map[string]string{"a": "b"}}
	if !perNode.hasNodeCredential() {
		t.Fatal("按节点令牌应满足条件")
	}
}
