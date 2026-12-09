package api

import (
	"encoding/json"
	"net/http"

	"omni-console/engine/internal/conn"
	zkx "omni-console/engine/internal/zookeeper"
)

// ZookeeperHandler Zookeeper 操作 HTTP API。
type ZookeeperHandler struct {
	mgr   *zkx.Manager
	conns *conn.Service
}

// NewZookeeperHandler 构造 Zookeeper Handler。
func NewZookeeperHandler(mgr *zkx.Manager, conns *conn.Service) *ZookeeperHandler {
	return &ZookeeperHandler{mgr: mgr, conns: conns}
}

// Register 注册 Zookeeper 路由。
func (h *ZookeeperHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/zk/{id}/children", h.children)
	mux.HandleFunc("GET /api/zk/{id}/node", h.node)
	mux.HandleFunc("POST /api/zk/{id}/create", h.create)
	mux.HandleFunc("POST /api/zk/{id}/set", h.set)
	mux.HandleFunc("POST /api/zk/{id}/delete", h.delete)
}

func (h *ZookeeperHandler) children(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}
	list, err := h.mgr.Children(r.Context(), cfg, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *ZookeeperHandler) node(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}
	info, err := h.mgr.Get(r.Context(), cfg, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

type zkNodeReq struct {
	Path string `json:"path"`
	Data string `json:"data"`
}

func (h *ZookeeperHandler) create(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req zkNodeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Create(r.Context(), cfg, req.Path, req.Data); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *ZookeeperHandler) set(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req zkNodeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Set(r.Context(), cfg, req.Path, req.Data); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *ZookeeperHandler) delete(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req zkNodeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Delete(r.Context(), cfg, req.Path); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
