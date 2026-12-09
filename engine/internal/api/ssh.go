package api

import (
	"encoding/json"
	"net/http"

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
	mux.HandleFunc("GET /api/ssh/{id}/download", h.download)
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

func (h *SSHHandler) download(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	content, err := h.mgr.Download(cfg, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path, "content": content})
}
