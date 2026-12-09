// Package web 内嵌前端构建产物（dist），使单个二进制即可提供 UI 与 API。
//
// 构建流程：
//
//	cd frontend && npm run build        # 生成 frontend/dist
//	scripts/build.ps1                   # 复制 dist 到 internal/web/dist 并编译
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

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
