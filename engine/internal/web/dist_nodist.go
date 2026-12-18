//go:build nodist

package web

import "embed"

// distFS 在 nodist 构建下是空值：桌面端（Tauri）自己用 frontend/dist 渲染界面，
// 引擎只提供 API，没必要再背一份同样的静态资源（省约 20 MB）。
// 此时 Enabled() 返回 false，app 不会注册 SPA 托管。
var distFS embed.FS
