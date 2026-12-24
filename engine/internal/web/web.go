// Package web 内嵌前端构建产物（dist），使单个二进制即可提供 UI 与 API。
//
// 构建流程：
//
//	cd frontend && npm run build        # 生成 frontend/dist
//	node scripts/gzip-dist.mjs frontend/dist engine/internal/web/dist
//	scripts/build.ps1                   # 一步完成上面两步并编译
//
// dist 里存放的是**预压缩**产物（除图片/字体外，每个文件都是 <name>.gz）。
// 这样做是因为 go:embed 原样嵌入：19MB 的前端会让二进制胖 19MB，而 gzip 后只占约 1/3。
// Handler 按 Accept-Encoding 直接返回 gzip 字节，浏览器自行解压，服务端没有解压开销；
// 对不带 Accept-Encoding 的客户端（curl、健康检查、部分代理）会就地解压后返回，
// 同时对「未压缩的 dist」保持兼容，方便本地直接 npm run build 后编译调试。
//
// 桌面端（Tauri）的 UI 由壳自己提供，构建 sidecar 时加 -tags nodist 即可跳过
// 这份嵌入（distFS 为空，Enabled() 返回 false），引擎只管 API。
package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// distFS 由 dist_embedded.go（默认）或 dist_nodist.go（-tags nodist）提供。

// gzipExt 是预压缩产物的后缀。
const gzipExt = ".gz"

// contentTypes 显式声明前端会用到的类型。
// 不依赖 mime.TypeByExtension：它在 Windows 上读注册表，容器里读 /etc/mime.types，
// 两侧结果可能不一致（典型是 .js / .wasm 被识别成 text/plain 或 application/octet-stream，
// 前者会让 <script type="module"> 被拒绝执行，后者会让 WebAssembly.instantiateStreaming 失败）。
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".map":   "application/json; charset=utf-8",
	".wasm":  "application/wasm",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".webp":  "image/webp",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".txt":   "text/plain; charset=utf-8",
}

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
	if _, err := fs.Stat(sub, "index.html"); err == nil {
		return true
	}
	if _, err := fs.Stat(sub, "index.html"+gzipExt); err == nil {
		return true
	}
	return false
}

// Handler 返回 SPA 静态资源处理器：
//   - 命中真实文件（.gz 或原文件）→ 直接返回
//   - 未命中（前端路由）→ 回退到 index.html
func Handler() (http.Handler, error) {
	sub, err := FS()
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if serveAsset(w, r, sub, name) {
			return
		}
		// 前端路由（/connections、/sql/xxx …）回退到 index.html
		if serveAsset(w, r, sub, "index.html") {
			return
		}
		http.NotFound(w, r)
	}), nil
}

// serveAsset 尝试返回 name 对应的资源，命中返回 true。
// 优先取预压缩形态（name.gz），没有则退回原文件，从而同时兼容压缩/未压缩两种 dist。
func serveAsset(w http.ResponseWriter, r *http.Request, sub fs.FS, name string) bool {
	if raw, err := fs.ReadFile(sub, name+gzipExt); err == nil {
		writeAsset(w, r, name, raw, true)
		return true
	}
	if raw, err := fs.ReadFile(sub, name); err == nil {
		writeAsset(w, r, name, raw, false)
		return true
	}
	return false
}

// writeAsset 输出资源。gzipped 为 true 时 raw 是 gzip 字节：
// 客户端接受 gzip 就直接透传（加 Content-Encoding），否则就地解压，保证任何客户端都能拿到内容。
func writeAsset(w http.ResponseWriter, r *http.Request, name string, raw []byte, gzipped bool) {
	body := raw
	if gzipped {
		w.Header().Set("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			w.Header().Set("Content-Encoding", "gzip")
		} else {
			zr, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				http.Error(w, "静态资源解压失败", http.StatusInternalServerError)
				return
			}
			plain, err := io.ReadAll(zr)
			_ = zr.Close()
			if err != nil {
				http.Error(w, "静态资源解压失败", http.StatusInternalServerError)
				return
			}
			body = plain
		}
	}
	if ct, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		w.Header().Set("Content-Type", ct)
	}
	// 带内容哈希的 assets 可以长期缓存；index.html 必须每次校验，
	// 否则前端更新后用户仍用旧 index 去加载已被删除的 chunk，页面直接白屏。
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	// ServeContent 负责 Content-Length 与条件请求；name 传未压缩名以正确推断类型。
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
}

// acceptsGzip 判断客户端是否接受 gzip。
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		if strings.Contains(strings.ToLower(part), "gzip") {
			return true
		}
	}
	return false
}
