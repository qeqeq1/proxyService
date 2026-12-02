package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// controller 托管升级包：agent 默认从 controller 下载，不依赖 GitHub 或镜像。
//
// 端点只读、路径固定、要求节点令牌；包内容仍然要过 sha256 与 Ed25519 验签，
// controller 只是搬运工，被入侵也造不出能通过验签的二进制。

func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()

	hasher := sha256.New()
	size, err := io.Copy(hasher, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), size, nil
}

// applyArtifact 更新托管的 agent 包信息。空值表示保留原值。
//
// 后台安装新包后调用一次即生效：agentUpdateFor 与下载端点都读这里，
// 不需要重启 controller。
func (s *proxyServer) applyArtifact(path, targetVersion, signature, sha string) error {
	s.artifactMu.Lock()
	defer s.artifactMu.Unlock()

	if path != "" && path != s.artifactPath {
		hash, size, err := hashFile(path)
		if err != nil {
			return err
		}
		s.artifactPath, s.artifactHash, s.artifactSize = path, hash, size
	}
	if sha != "" {
		s.artifactHash = sha
	}
	if targetVersion != "" {
		s.agentTargetVersion = targetVersion
	}
	if signature != "" {
		s.agentUpdateSig = signature
	}
	return nil
}

func (s *proxyServer) handleAgentArtifact(w http.ResponseWriter, r *http.Request) {
	arch := strings.TrimSpace(r.URL.Query().Get("arch"))

	s.artifactMu.RLock()
	asset, hasAsset := s.agentAssets["njust-proxy-linux-"+arch]
	path, hash := s.artifactPath, s.artifactHash
	s.artifactMu.RUnlock()

	if hasAsset {
		path, hash = asset.Path, asset.SHA256
	}
	if path == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	if err := s.authenticateNode(r.Header.Get("X-Node-ID"), r.Header.Get("X-Node-Token")); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}

	file, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
	w.Header().Set("X-Artifact-SHA256", hash)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, file)
}

// agentAsset 是某个架构的升级包：文件位置、摘要与签名。
type agentAsset struct {
	Path      string
	SHA256    string
	Signature string
}

// loadAgentRelease 读取发布目录里的 update-manifest.json，登记每个架构的包。
//
// 目录里放的就是 release 页面的产物：清单加三个二进制。这样 controller
// 能按节点架构分发，arm64 节点不会被推 amd64 的包。
func (s *proxyServer) loadAgentRelease(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, "update-manifest.json"))
	if err != nil {
		return err
	}
	var manifest struct {
		Version string `json:"version"`
		Assets  []struct {
			Name      string `json:"name"`
			SHA256    string `json:"sha256"`
			Signature string `json:"signature"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return err
	}

	assets := make(map[string]agentAsset)
	for _, item := range manifest.Assets {
		if !strings.HasPrefix(item.Name, "njust-proxy-linux-") {
			continue
		}
		path := filepath.Join(dir, item.Name)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		assets[item.Name] = agentAsset{Path: path, SHA256: item.SHA256, Signature: item.Signature}
	}
	if len(assets) == 0 {
		return errors.New("发布目录里没有可用的 linux 产物")
	}

	s.artifactMu.Lock()
	s.agentAssets = assets
	s.agentAssetsVersion = manifest.Version
	s.artifactMu.Unlock()
	return nil
}
