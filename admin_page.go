package main

import (
	"net/http"
	"path"
	"strings"
)

// 后台前端是 Vue 3 + Element Plus，源码在 admin-ui/，构建产物拷到
// assets/admin/ui 后编译进二进制。路由用 Hash 模式，服务端只需要
// 提供入口文件和 /__admin__/ui/ 下的静态资源。

// adminPageHTML 返回单页入口。
func adminPageHTML() ([]byte, error) {
	return adminUIFS.ReadFile("assets/admin/ui/index.html")
}

// handleAdminUIAsset 分发构建产物。文件名带内容哈希，可以长缓存。
func (s *proxyServer) handleAdminUIAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/__admin__/ui/")
	if name == "" || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := adminUIFS.ReadFile(path.Join("assets/admin/ui", name))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	switch {
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	case strings.HasSuffix(name, ".woff2"):
		w.Header().Set("Content-Type", "font/woff2")
	case strings.HasSuffix(name, ".woff"):
		w.Header().Set("Content-Type", "font/woff")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(data)
}
