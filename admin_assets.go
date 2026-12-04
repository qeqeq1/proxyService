package main

import "embed"

// 后台前端产物直接嵌进二进制，部署时不需要额外文件，也不依赖 CDN。
// admin-ui/ 是源码，构建后拷到 assets/admin/ui。
//
//go:embed assets/admin/ui
var adminUIFS embed.FS
