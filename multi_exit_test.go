package main

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// 开关关闭时 agent 照常上线，但领不到任务，只收到心跳。
func TestAgentPollDisabledWhenMultiExitOff(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("n1", "tok", "v0.1.8", ""); err != nil {
		t.Fatal(err)
	}
	server := &proxyServer{nodes: registry, agentToken: "tok"}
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
