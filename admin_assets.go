package main

import (
	"embed"
	"net/http"
	"strings"
)

// 后台静态资源（Tabler CSS/JS）直接嵌进二进制，部署时不需要额外文件，
// 也不依赖任何 CDN——内网环境同样能打开。
//
//go:embed assets/admin/*
var adminAssetFS embed.FS

func (s *proxyServer) handleAdminAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/__admin__/assets/")
	if name == "" || strings.Contains(name, "..") || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	data, err := adminAssetFS.ReadFile("assets/admin/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	switch {
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	// 文件名带版本后缀时才能长缓存；现在不带，给一天即可。
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}
