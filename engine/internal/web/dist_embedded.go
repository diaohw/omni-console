//go:build !nodist

package web

import "embed"

// distFS 是编译期嵌入的前端产物（scripts/build.ps1 会把 frontend/dist 复制过来）。
// 默认构建（server / Docker）走这里：一个二进制同时提供 UI 与 API。
//
//go:embed all:dist
var distFS embed.FS
