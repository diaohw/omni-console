package api

import (
	"encoding/json"
	"net/http"

	"omni-console/engine/internal/conn"
	esx "omni-console/engine/internal/es"
)

// ESHandler Elasticsearch 操作 HTTP API。
type ESHandler struct {
	mgr   *esx.Manager
	conns *conn.Service
}

// NewESHandler 构造 ES Handler。
func NewESHandler(mgr *esx.Manager, conns *conn.Service) *ESHandler {
	return &ESHandler{mgr: mgr, conns: conns}
}

// Register 注册 ES 路由。
func (h *ESHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/es/{id}/health", h.health)
	mux.HandleFunc("GET /api/es/{id}/overview", h.overview)
	mux.HandleFunc("GET /api/es/{id}/indices", h.indices)
	mux.HandleFunc("GET /api/es/{id}/index-stats", h.indexStats)
	mux.HandleFunc("GET /api/es/{id}/mapping", h.mapping)
	mux.HandleFunc("POST /api/es/{id}/search", h.search)
	mux.HandleFunc("POST /api/es/{id}/index", h.indexDoc)
	mux.HandleFunc("POST /api/es/{id}/delete", h.deleteDoc)
}

func (h *ESHandler) health(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	result, err := h.mgr.Health(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *ESHandler) indices(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Indices(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *ESHandler) overview(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	result, err := h.mgr.Overview(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *ESHandler) indexStats(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.IndexStats(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *ESHandler) mapping(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	index := r.URL.Query().Get("index")
	result, err := h.mgr.Mapping(r.Context(), cfg, index)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type esSearchReq struct {
	Index string `json:"index"`
	Query string `json:"query"`
}

func (h *ESHandler) search(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req esSearchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result, err := h.mgr.Search(r.Context(), cfg, req.Index, req.Query)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type esDocReq struct {
	Index string `json:"index"`
	ID    string `json:"id"`
	Doc   string `json:"doc"`
}

func (h *ESHandler) indexDoc(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req esDocReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.IndexDoc(r.Context(), cfg, req.Index, req.ID, req.Doc); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *ESHandler) deleteDoc(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req esDocReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.DeleteDoc(r.Context(), cfg, req.Index, req.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
