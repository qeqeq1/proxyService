package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 后台更新分两步，且必须分开：
//
//  1. 检查：只读 GitHub API，返回有没有新版本。随时可以点，不改任何状态。
//  2. 应用：人工点击后才下载、验签、落盘。没有签名一律拒绝。
//
// 不做定时自动升级：升级会让服务或节点短暂不可用，什么时候承担这个代价由人决定。

const (
	defaultUpdateRepo    = "qeqeq1/proxyService"
	defaultUpdateAPIBase = "https://api.github.com"
	// 只接受来自这些 host 的安装包；重定向的每一跳都校验。
	updateCheckTimeout = 20 * time.Second
	updateFetchTimeout = 5 * time.Minute
)

// releaseAsset 是 GitHub release 里的一个附件。
type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// githubRelease 只取用得到的字段。
type githubRelease struct {
	TagName     string         `json:"tag_name"`
	Name        string         `json:"name"`
	Body        string         `json:"body"`
	HTMLURL     string         `json:"html_url"`
	PublishedAt string         `json:"published_at"`
	Prerelease  bool           `json:"prerelease"`
	Assets      []releaseAsset `json:"assets"`
}

// updateInfo 是检查结果，纯数据，不含任何已下载内容。
type updateInfo struct {
	Current     string         `json:"current"`
	Latest      string         `json:"latest"`
	HasUpdate   bool           `json:"hasUpdate"`
	PublishedAt string         `json:"publishedAt,omitempty"`
	Notes       string         `json:"notes,omitempty"`
	URL         string         `json:"url,omitempty"`
	Platform    string         `json:"platform"`
	Manifest    bool           `json:"manifest"`
	Assets      []releaseAsset `json:"assets,omitempty"`
	CheckedAt   string         `json:"checkedAt"`
	Error       string         `json:"error,omitempty"`
}

// platformAssetName 返回当前进程对应的二进制文件名，与 CI 产物命名一致。
func platformAssetName() string {
	name := fmt.Sprintf("njust-proxy-%s-%s", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// updateEndpoint 决定 GitHub 请求地址。仓库与 API 前缀都可以在设置里改，
// 便于镜像或自建反代；默认走官方。
func (s *proxyServer) updateEndpoint() (repo, apiBase string) {
	repo = defaultUpdateRepo
	apiBase = defaultUpdateAPIBase
	if s.config != nil {
		if value := strings.TrimSpace(s.config.setting("github_repo", "")); value != "" {
			repo = value
		}
		if value := strings.TrimSpace(s.config.setting("github_api_base", "")); value != "" {
			apiBase = strings.TrimRight(value, "/")
		}
	}
	return repo, apiBase
}

// fetchLatestRelease 读 GitHub 的 latest release，不下载任何资产。
func (s *proxyServer) fetchLatestRelease(ctx context.Context) (*githubRelease, error) {
	repo, apiBase := s.updateEndpoint()
	target := fmt.Sprintf("%s/repos/%s/releases/latest", apiBase, repo)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	// GitHub API 要求带 User-Agent，缺了直接 403。
	request.Header.Set("User-Agent", "njust-proxy/"+version)
	request.Header.Set("Accept", "application/vnd.github+json")

	client := &http.Client{Timeout: updateCheckTimeout}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("请求 GitHub 失败: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotFound {
		return nil, errors.New("仓库没有已发布的 Release")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub 返回 %d", response.StatusCode)
	}

	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&release); err != nil {
		return nil, fmt.Errorf("解析 Release 失败: %w", err)
	}
	return &release, nil
}

// checkForUpdate 只比较版本，返回给后台展示，不改任何状态。
func (s *proxyServer) checkForUpdate(ctx context.Context) updateInfo {
	info := updateInfo{
		Current:   version,
		Platform:  platformAssetName(),
		CheckedAt: time.Now().Format("2006-01-02 15:04:05"),
	}

	release, err := s.fetchLatestRelease(ctx)
	if err != nil {
		info.Error = err.Error()
		return info
	}

	info.Latest = release.TagName
	info.PublishedAt = release.PublishedAt
	info.Notes = release.Body
	info.URL = release.HTMLURL
	info.Assets = release.Assets
	info.HasUpdate = compareVersions(release.TagName, version) > 0

	for _, asset := range release.Assets {
		if asset.Name == "update-manifest.json" {
			info.Manifest = true
			break
		}
	}

	// 没有清单说明这批产物没签名，能检测到新版本也装不了，提前说清楚。
	if info.HasUpdate && !info.Manifest {
		info.Error = "新版本没有 update-manifest.json，无法验签，不能自动安装"
	}
	return info
}

// updateManifest 是 CI 生成的清单：每个产物的摘要与签名。
type updateManifest struct {
	Version string               `json:"version"`
	Notes   string               `json:"notes,omitempty"`
	Assets  []updateManifestItem `json:"assets"`
}

type updateManifestItem struct {
	Name      string `json:"name"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

// findAsset 按名字取附件。
func findAsset(assets []releaseAsset, name string) (releaseAsset, bool) {
	for _, asset := range assets {
		if asset.Name == name {
			return asset, true
		}
	}
	return releaseAsset{}, false
}

// fetchManifest 下载并解析清单。
func (s *proxyServer) fetchManifest(ctx context.Context) (*updateManifest, error) {
	release, err := s.fetchLatestRelease(ctx)
	if err != nil {
		return nil, err
	}
	asset, ok := findAsset(release.Assets, "update-manifest.json")
	if !ok {
		return nil, errors.New("Release 里没有 update-manifest.json，产物未签名")
	}

	body, err := s.downloadAsset(ctx, asset.URL, 1<<20)
	if err != nil {
		return nil, err
	}
	var manifest updateManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("清单格式错误: %w", err)
	}
	if compareVersions(manifest.Version, release.TagName) != 0 {
		return nil, fmt.Errorf("清单版本 %s 与 Release %s 不一致", manifest.Version, release.TagName)
	}
	return &manifest, nil
}

// downloadAsset 下载附件，限制大小，重定向逐跳校验。
func (s *proxyServer) downloadAsset(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	rawURL = s.resolveDownloadURL(rawURL)
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "https" {
		return nil, errors.New("升级包必须通过 HTTPS 下载")
	}

	client := &http.Client{
		Timeout: updateFetchTimeout,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if request.URL.Scheme != "https" {
				return errors.New("重定向到了非 HTTPS 地址")
			}
			if !hostAllowed(request.URL.Hostname(), s.updateAllowedHosts()) {
				return fmt.Errorf("重定向到了白名单之外的 host %q", request.URL.Hostname())
			}
			return nil
		},
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "njust-proxy/"+version)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载失败，HTTP %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errors.New("文件超过大小上限")
	}
	return body, nil
}

// updateDownloadPrefix 是下载 GitHub 资产时拼接的前缀。
//
// 国内服务器常见情况：api.github.com 能通（检查更新正常），但
// github.com/releases/download 的 TLS 握手会超时。这时把前缀设成
// https://gh-proxy.com/ 之类的镜像即可，检查仍然走官方 API。
func (s *proxyServer) updateDownloadPrefix() string {
	if s.config == nil {
		return ""
	}
	return strings.TrimSpace(s.config.setting("update_download_prefix", ""))
}

// resolveDownloadURL 按配置的前缀改写下载地址；没配前缀时原样返回。
func (s *proxyServer) resolveDownloadURL(rawURL string) string {
	prefix := s.updateDownloadPrefix()
	if prefix == "" || strings.HasPrefix(rawURL, prefix) {
		return rawURL
	}
	return strings.TrimRight(prefix, "/") + "/" + rawURL
}

// updateAllowedHosts 是下载与验签时允许的 host。
func (s *proxyServer) updateAllowedHosts() []string {
	var hosts []string
	switch {
	case s.config != nil && strings.TrimSpace(s.config.setting("update_hosts", "")) != "":
		hosts = splitList(s.config.setting("update_hosts", ""))
	case os.Getenv("PROXY_UPDATE_HOSTS") != "":
		hosts = splitList(os.Getenv("PROXY_UPDATE_HOSTS"))
	default:
		hosts = []string{
			"github.com",
			"objects.githubusercontent.com",
			"release-assets.githubusercontent.com",
		}
	}

	// 配了镜像前缀时，自动放行前缀本身的 host，否则改走镜像会被白名单挡住。
	if prefix := s.updateDownloadPrefix(); prefix != "" {
		if parsed, err := url.Parse(prefix); err == nil && parsed.Hostname() != "" {
			hosts = append(hosts, parsed.Hostname())
		}
	}
	return hosts
}

// applyResult 描述一次人工触发的更新结果。
type applyResult struct {
	Target  string `json:"target"`
	Version string `json:"version"`
	Message string `json:"message"`
}

// installVerified 下载指定产物并完成 sha256 与 Ed25519 双重校验。
func (s *proxyServer) installVerified(ctx context.Context, asset releaseAsset, item updateManifestItem, publicKey string) ([]byte, error) {
	body, err := s.downloadAsset(ctx, asset.URL, maxUpdateBytes)
	if err != nil {
		return nil, err
	}

	key, err := parseUpdatePublicKey(publicKey)
	if err != nil {
		return nil, err
	}
	if err := verifyUpdateContent(body, agentUpdate{
		Version:   item.Name,
		URL:       asset.URL,
		SHA256:    item.SHA256,
		Signature: item.Signature,
	}, updatePolicy{PublicKey: key, AllowedHosts: s.updateAllowedHosts()}); err != nil {
		return nil, err
	}
	return body, nil
}

// applyAgentUpdate 把新版本 agent 包写入托管目录，并更新下发给节点的版本与签名。
//
// 只改配置和文件，不重启 controller，也不直接动任何节点：agent 在下一次 poll
// 时才会收到升级指令。
func (s *proxyServer) applyAgentUpdate(ctx context.Context) (*applyResult, error) {
	if s.config == nil {
		return nil, errors.New("配置库未启用")
	}
	publicKey := s.config.setting("update_pubkey", "")
	if strings.TrimSpace(publicKey) == "" {
		return nil, errors.New("没有配置升级公钥，拒绝安装")
	}

	manifest, err := s.fetchManifest(ctx)
	if err != nil {
		return nil, err
	}
	if compareVersions(manifest.Version, version) <= 0 {
		return nil, fmt.Errorf("清单版本 %s 不高于当前 %s", manifest.Version, version)
	}

	name := platformAssetName()
	var item updateManifestItem
	found := false
	for _, candidate := range manifest.Assets {
		if candidate.Name == name {
			item, found = candidate, true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("清单里没有 %s", name)
	}

	release, err := s.fetchLatestRelease(ctx)
	if err != nil {
		return nil, err
	}
	asset, ok := findAsset(release.Assets, name)
	if !ok {
		return nil, fmt.Errorf("Release 里没有 %s", name)
	}

	body, err := s.installVerified(ctx, asset, item, publicKey)
	if err != nil {
		return nil, err
	}

	// 落盘到 artifact 目录；controller 的 --agent-artifact 若指向这里，自动生效。
	target := s.config.setting("agent_artifact_path", "")
	if target == "" {
		target = filepath.Join(filepath.Dir(s.config.path), "agent.bin")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return nil, err
	}
	if err := os.WriteFile(target+".tmp", body, 0o750); err != nil {
		return nil, err
	}
	if err := os.Rename(target+".tmp", target); err != nil {
		return nil, err
	}

	// 只有全部成功才改配置，避免节点拿到指向坏包的指令。
	if err := s.config.setSetting("agent_artifact_path", target); err != nil {
		return nil, err
	}
	if err := s.config.setSetting("agent_target_version", manifest.Version); err != nil {
		return nil, err
	}
	if err := s.config.setSetting("agent_update_signature", item.Signature); err != nil {
		return nil, err
	}
	if err := s.config.setSetting("agent_artifact_sha256", item.SHA256); err != nil {
		return nil, err
	}
	// 同步内存状态：下一个 poll 就要用新的版本与签名下发，不能等重启。
	if err := s.applyArtifact(target, manifest.Version, item.Signature, item.SHA256); err != nil {
		return nil, err
	}
	writeAuditTrail("update_agent", s.adminUser, manifest.Version)

	return &applyResult{
		Target:  "agent",
		Version: manifest.Version,
		Message: "已写入 " + target + "，节点将在下次心跳时升级",
	}, nil
}

// applyControllerUpdate 替换 controller 自身二进制，然后退出让 systemd 拉起。
//
// 保留上一份为 .old，升级失败时人工改回即可。替换前先校验，校验不过不动旧文件。
func (s *proxyServer) applyControllerUpdate(ctx context.Context) (*applyResult, error) {
	publicKey := ""
	if s.config != nil {
		publicKey = s.config.setting("update_pubkey", "")
	}
	if strings.TrimSpace(publicKey) == "" {
		publicKey = defaultUpdatePubKey
	}
	if strings.TrimSpace(publicKey) == "" {
		return nil, errors.New("没有配置升级公钥，拒绝安装")
	}

	manifest, err := s.fetchManifest(ctx)
	if err != nil {
		return nil, err
	}
	if compareVersions(manifest.Version, version) <= 0 {
		return nil, fmt.Errorf("清单版本 %s 不高于当前 %s", manifest.Version, version)
	}

	name := platformAssetName()
	var item updateManifestItem
	found := false
	for _, candidate := range manifest.Assets {
		if candidate.Name == name {
			item, found = candidate, true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("清单里没有 %s", name)
	}

	release, err := s.fetchLatestRelease(ctx)
	if err != nil {
		return nil, err
	}
	asset, ok := findAsset(release.Assets, name)
	if !ok {
		return nil, fmt.Errorf("Release 里没有 %s", name)
	}

	body, err := s.installVerified(ctx, asset, item, publicKey)
	if err != nil {
		return nil, err
	}

	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	newPath := executable + ".new"
	if err := os.WriteFile(newPath, body, 0o750); err != nil {
		return nil, fmt.Errorf("写入新二进制失败（检查目录权限）: %w", err)
	}

	// 先改名备份，再就位；两步之间的窗口极小，失败时旧文件一定还在。
	backup := executable + ".old"
	_ = os.Remove(backup)
	if err := os.Rename(executable, backup); err != nil {
		return nil, fmt.Errorf("备份旧二进制失败: %w", err)
	}
	if err := os.Rename(newPath, executable); err != nil {
		// 尽力恢复，避免服务彻底起不来。
		_ = os.Rename(backup, executable)
		return nil, fmt.Errorf("替换二进制失败: %w", err)
	}

	writeAuditTrail("update_controller", s.adminUser, manifest.Version)
	return &applyResult{
		Target:  "controller",
		Version: manifest.Version,
		Message: "已替换为 " + manifest.Version + "，服务即将重启",
	}, nil
}
