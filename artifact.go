package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strconv"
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

func (s *proxyServer) handleAgentArtifact(w http.ResponseWriter, r *http.Request) {
	if s.artifactPath == "" {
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

	file, err := os.Open(s.artifactPath)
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
	w.Header().Set("X-Artifact-SHA256", s.artifactHash)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, file)
}
