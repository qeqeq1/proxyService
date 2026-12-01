package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// 检查更新只读 GitHub，按 tag 比较版本，并识别有没有签名清单。
func TestCheckForUpdateParsesRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/releases/latest" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// GitHub API 缺 User-Agent 会返回 403，这里顺带确认请求带了。
		if r.Header.Get("User-Agent") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: "v9.9.9",
			Body:    "测试说明",
			Assets: []releaseAsset{
				{Name: "update-manifest.json", URL: "https://example.com/update-manifest.json"},
				{Name: "njust-proxy-linux-amd64", URL: "https://example.com/bin"},
			},
		})
	}))
	defer server.Close()

	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()
	if err := config.setSetting("github_api_base", server.URL); err != nil {
		t.Fatal(err)
	}
	if err := config.setSetting("github_repo", "o/r"); err != nil {
		t.Fatal(err)
	}

	proxy := &proxyServer{config: config}
	info := proxy.checkForUpdate(context.Background())

	if info.Latest != "v9.9.9" {
		t.Fatalf("latest = %q", info.Latest)
	}
	if !info.HasUpdate {
		t.Fatal("新版本应当被识别为可更新")
	}
	if !info.Manifest {
		t.Fatal("应当识别到 update-manifest.json")
	}
	if info.Notes != "测试说明" {
		t.Fatalf("notes = %q", info.Notes)
	}
	if info.Error != "" {
		t.Fatalf("error = %q", info.Error)
	}
}

// 没有清单时仍然报告有新版本，但标记为不能安装。
func TestCheckForUpdateWithoutManifest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: "v9.9.9",
			Assets:  []releaseAsset{{Name: "njust-proxy-linux-amd64"}},
		})
	}))
	defer server.Close()

	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()
	config.setSetting("github_api_base", server.URL)
	config.setSetting("github_repo", "o/r")

	info := (&proxyServer{config: config}).checkForUpdate(context.Background())
	if !info.HasUpdate || info.Manifest {
		t.Fatalf("hasUpdate=%v manifest=%v", info.HasUpdate, info.Manifest)
	}
	if info.Error == "" {
		t.Fatal("缺清单时应当给出不能安装的提示")
	}
}

// GitHub 返回错误状态时，检查结果只带错误，不伪造版本。
func TestCheckForUpdateError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()
	config.setSetting("github_api_base", server.URL)
	config.setSetting("github_repo", "o/r")

	info := (&proxyServer{config: config}).checkForUpdate(context.Background())
	if info.Error == "" {
		t.Fatal("应当带上错误信息")
	}
	if info.Latest != "" || info.HasUpdate {
		t.Fatalf("失败时不应报告版本: %+v", info)
	}
}

func TestPlatformAssetName(t *testing.T) {
	name := platformAssetName()
	if name == "" || name[:12] != "njust-proxy-" {
		t.Fatalf("unexpected asset name %q", name)
	}
}

// 没有公钥时任何安装都必须被拒绝，避免退化成只校验 sha256。
func TestApplyAgentUpdateRequiresPublicKey(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	proxy := &proxyServer{config: config}
	if _, err := proxy.applyAgentUpdate(context.Background()); err == nil {
		t.Fatal("没有公钥时应当拒绝安装")
	}
}

func TestApplyControllerUpdateRequiresPublicKey(t *testing.T) {
	previous := defaultUpdatePubKey
	defaultUpdatePubKey = ""
	defer func() { defaultUpdatePubKey = previous }()

	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer config.close()

	proxy := &proxyServer{config: config}
	if _, err := proxy.applyControllerUpdate(context.Background()); err == nil {
		t.Fatal("没有公钥时应当拒绝安装")
	}
}

// 公钥解析要能接受 base64 与 hex 两种写法。
func TestParseUpdatePublicKeyFormats(t *testing.T) {
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = byte(index)
	}
	if _, err := parseUpdatePublicKey(base64.StdEncoding.EncodeToString(raw)); err != nil {
		t.Fatalf("base64: %v", err)
	}
	if _, err := parseUpdatePublicKey("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"); err != nil {
		t.Fatalf("hex: %v", err)
	}
	if _, err := parseUpdatePublicKey("short"); err == nil {
		t.Fatal("长度不对应当报错")
	}
}
