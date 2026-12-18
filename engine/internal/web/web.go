// Package web 内嵌前端构建产物（dist），使单个二进制即可提供 UI 与 API。
//
// 构建流程：
//
//	cd frontend && npm run build        # 生成 frontend/dist
//	scripts/build.ps1                   # 复制 dist 到 internal/web/dist 并编译
//
// 桌面端（Tauri）的 UI 由壳自己提供，构建 sidecar 时加 -tags nodist 即可跳过
// 这份嵌入（distFS 为空，Enabled() 返回 false），引擎只管 API。
package web

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// distFS 由 dist_embedded.go（默认）或 dist_nodist.go（-tags nodist）提供。

// FS 返回前端静态资源根目录（dist 的内容）。
func FS() (fs.FS, error) {
	return fs.Sub(distFS, "dist")
}

// Enabled 判断是否打包了真实前端（占位 index.html 也视为可托管）。
func Enabled() bool {
	sub, err := FS()
	if err != nil {
		return false
	}
	_, err = fs.Stat(sub, "index.html")
	return err == nil
}

// Handler 返回 SPA 静态资源处理器：
//   - 命中真实文件 → 直接返回
//   - 未命中（前端路由）→ 回退到 index.html
func Handler() (http.Handler, error) {
	sub, err := FS()
	if err != nil {
		return nil, err
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upath := path.Clean("/" + r.URL.Path)
		if upath == "/" {
			fileServer.ServeHTTP(w, r)
			return
		}
		if f, err := sub.Open(strings.TrimPrefix(upath, "/")); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		// 前端路由（/connections、/sql/xxx …）回退到 index.html
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileServer.ServeHTTP(w, r2)
	}), nil
}
