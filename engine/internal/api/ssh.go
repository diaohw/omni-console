package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"omni-console/engine/internal/conn"
	sshx "omni-console/engine/internal/ssh"
)

// SSHHandler SSH/SFTP 文件管理 HTTP API。
type SSHHandler struct {
	mgr   *sshx.Manager
	conns *conn.Service
}

// NewSSHHandler 构造 SSH Handler。
func NewSSHHandler(mgr *sshx.Manager, conns *conn.Service) *SSHHandler {
	return &SSHHandler{mgr: mgr, conns: conns}
}

// Register 注册 SFTP 文件管理路由。
func (h *SSHHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ssh/{id}/files", h.files)
	mux.HandleFunc("GET /api/ssh/{id}/file", h.readFile)
	mux.HandleFunc("POST /api/ssh/{id}/file", h.writeFile)
	mux.HandleFunc("DELETE /api/ssh/{id}/file", h.deleteFile)
	mux.HandleFunc("POST /api/ssh/{id}/mkdir", h.mkdir)
	mux.HandleFunc("POST /api/ssh/{id}/rename", h.rename)
	mux.HandleFunc("POST /api/ssh/{id}/chmod", h.chmod)
	mux.HandleFunc("POST /api/ssh/{id}/upload", h.upload)
	mux.HandleFunc("GET /api/ssh/{id}/upload/stat", h.uploadStat)
	mux.HandleFunc("PUT /api/ssh/{id}/upload/chunk", h.uploadChunk)
	mux.HandleFunc("POST /api/ssh/{id}/upload/finish", h.uploadFinish)
	mux.HandleFunc("GET /api/ssh/{id}/download", h.download)
	mux.HandleFunc("POST /api/ssh/{id}/download/to", h.downloadTo)
	mux.HandleFunc("GET /api/ssh/{id}/stats", h.stats)
	mux.HandleFunc("GET /api/ssh/{id}/procs", h.procs)
	mux.HandleFunc("GET /api/ssh/{id}/sysinfo", h.sysinfo)
}

// stats 运行状态：CPU / 内存 / 交换 / 网卡速率 / 磁盘挂载点。
func (h *SSHHandler) stats(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	st, err := h.mgr.CollectStats(cfg)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// procs 进程列表（按 CPU 倒序，最多 15 条）。
func (h *SSHHandler) procs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.ListProcs(cfg)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// sysinfo 系统信息：操作系统 / 内核 / CPU 型号 / 内存交换明细 / 网卡累计流量 / 文件系统。
func (h *SSHHandler) sysinfo(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	info, err := h.mgr.GetSysInfo(cfg)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *SSHHandler) files(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	list, err := h.mgr.ListFiles(cfg, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *SSHHandler) readFile(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	content, err := h.mgr.ReadFile(cfg, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path, "content": content})
}

type sshWriteReq struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (h *SSHHandler) writeFile(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req sshWriteReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.WriteFile(cfg, req.Path, req.Content); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *SSHHandler) deleteFile(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	if err := h.mgr.Delete(cfg, path); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type sshMkdirReq struct {
	Path string `json:"path"`
}

func (h *SSHHandler) mkdir(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req sshMkdirReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Mkdir(cfg, req.Path); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type sshRenameReq struct {
	OldPath string `json:"oldPath"`
	NewPath string `json:"newPath"`
}

func (h *SSHHandler) rename(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req sshRenameReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Rename(cfg, req.OldPath, req.NewPath); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type sshChmodReq struct {
	Path string `json:"path"`
	Mode uint32 `json:"mode"`
}

func (h *SSHHandler) chmod(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req sshChmodReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Chmod(cfg, req.Path, req.Mode); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type sshUploadReq struct {
	Path    string `json:"path"`
	Content string `json:"content"` // base64
}

func (h *SSHHandler) upload(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req sshUploadReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Upload(cfg, req.Path, req.Content); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// uploadStat 查远端文件大小，供前端判断能否断点续传。
func (h *SSHHandler) uploadStat(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeErr(w, http.StatusBadRequest, errors.New("path 不能为空"))
		return
	}
	size, err := h.mgr.StatSize(cfg, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if size < 0 {
		size = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{"exists": size > 0, "size": size})
}

// uploadChunk 接收一段原始二进制流（Blob 直传，不经 base64）追加到远端文件。
// offset 为已写字节数，后端先 stat 校验再追加，不一致回 409 让前端重新对齐。
func (h *SSHHandler) uploadChunk(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	q := r.URL.Query()
	path := q.Get("path")
	offset, offErr := strconv.ParseInt(q.Get("offset"), 10, 64)
	total, totErr := strconv.ParseInt(q.Get("total"), 10, 64)
	if path == "" || offErr != nil || totErr != nil || offset < 0 || total < 0 || offset > total {
		writeErr(w, http.StatusBadRequest, errors.New("path / offset / total 参数不合法"))
		return
	}
	size, err := h.mgr.UploadChunk(cfg, path, offset, r.Body)
	if errors.Is(err, sshx.ErrOffsetMismatch) {
		writeErr(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"size": size, "total": total})
}

type sshFinishReq struct {
	TmpPath string `json:"tmpPath"`
	DstPath string `json:"dstPath"`
}

// uploadFinish 把 x.part 原子换名成正式文件。
func (h *SSHHandler) uploadFinish(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req sshFinishReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.TmpPath == "" || req.DstPath == "" {
		writeErr(w, http.StatusBadRequest, errors.New("tmpPath / dstPath 不能为空"))
		return
	}
	if err := h.mgr.FinishUpload(cfg, req.TmpPath, req.DstPath); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// download 流式返回远端文件：浏览器/WebView 直接落盘，不经 base64、不进内存。
// 支持 Range（Accept-Ranges: bytes），浏览器下载器的暂停/续传因此可用。
func (h *SSHHandler) download(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeErr(w, http.StatusBadRequest, errors.New("path 不能为空"))
		return
	}
	size, err := h.mgr.StatSize(cfg, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if size < 0 {
		writeErr(w, http.StatusNotFound, errors.New("文件不存在"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", attachmentHeader(filepath.Base(path)))
	w.Header().Set("Accept-Ranges", "bytes")

	start, end, partial := parseRange(r.Header.Get("Range"), size)
	if partial && start >= size {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		writeErr(w, http.StatusRequestedRangeNotSatisfiable, errors.New("范围超出文件大小"))
		return
	}
	if partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	// 响应头已经发出，中途出错只能记日志、断开连接。
	var streamErr error
	if partial {
		_, streamErr = h.mgr.DownloadStreamRange(cfg, path, w, start, end-start+1)
	} else {
		_, streamErr = h.mgr.DownloadStream(cfg, path, w)
	}
	if streamErr != nil {
		log.Printf("[ssh] 下载中断 %s: %v", path, streamErr)
	}
}

// parseRange 解析最简单的 bytes=a-b / bytes=a- / bytes=-n 形式（浏览器续传够用）。
func parseRange(header string, size int64) (start, end int64, ok bool) {
	if !strings.HasPrefix(header, "bytes=") || size <= 0 {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if i := strings.IndexByte(spec, ','); i >= 0 {
		spec = spec[:i] // 多段范围只取第一段
	}
	l, r, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false
	}
	if l == "" { // bytes=-n：最后 n 字节
		n, err := strconv.ParseInt(r, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, true
	}
	s, err := strconv.ParseInt(l, 10, 64)
	if err != nil || s < 0 {
		return 0, 0, false
	}
	e := size - 1
	if r != "" {
		e, err = strconv.ParseInt(r, 10, 64)
		if err != nil || e < s {
			return 0, 0, false
		}
	}
	if e > size-1 {
		e = size - 1
	}
	return s, e, true
}

// attachmentHeader 生成 Content-Disposition：ASCII 兜底 + RFC 5987 的 UTF-8 文件名。
func attachmentHeader(name string) string {
	ascii := "download.bin"
	if isASCII(name) {
		ascii = name
	}
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", ascii, url.PathEscape(name))
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

type sshDownloadToReq struct {
	Path    string `json:"path"`
	DstPath string `json:"dstPath"` // 为空则落到用户下载目录
	Resume  *bool  `json:"resume"`  // 默认 true；false 表示丢弃残片重下
}

// downloadTo 由引擎把远端文件直接写到本机磁盘，供桌面端（单机模式）使用。
// 只接受本机回环地址调用：集群模式下不该让远端用户往服务器磁盘写文件。
func (h *SSHHandler) downloadTo(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r.RemoteAddr) {
		writeErr(w, http.StatusForbidden, errors.New("仅允许本机调用"))
		return
	}
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req sshDownloadToReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Path == "" {
		writeErr(w, http.StatusBadRequest, errors.New("path 不能为空"))
		return
	}
	if req.Resume != nil && !*req.Resume && req.DstPath != "" {
		// 显式要求重下：清掉残片与 meta。
		_ = os.Remove(req.DstPath + ".part")
		_ = os.Remove(req.DstPath + ".part.meta")
	}
	res, err := h.mgr.DownloadTo(cfg, req.Path, req.DstPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    res.Path,
		"size":    res.Size,
		"resumed": res.Resumed,
	})
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
