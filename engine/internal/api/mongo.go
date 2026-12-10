package api

import (
	"encoding/json"
	"net/http"

	"omni-console/engine/internal/conn"
	mongox "omni-console/engine/internal/mongo"
)

// MongoHandler MongoDB 操作 HTTP API。
type MongoHandler struct {
	mgr   *mongox.Manager
	conns *conn.Service
}

// NewMongoHandler 构造 MongoDB Handler。
func NewMongoHandler(mgr *mongox.Manager, conns *conn.Service) *MongoHandler {
	return &MongoHandler{mgr: mgr, conns: conns}
}

// Register 注册 MongoDB 路由。
func (h *MongoHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mongo/{id}/databases", h.databases)
	mux.HandleFunc("GET /api/mongo/{id}/collections", h.collections)
	mux.HandleFunc("POST /api/mongo/{id}/find", h.find)
	mux.HandleFunc("POST /api/mongo/{id}/insert", h.insert)
	mux.HandleFunc("POST /api/mongo/{id}/update", h.update)
	mux.HandleFunc("POST /api/mongo/{id}/delete", h.delete)
}

func (h *MongoHandler) databases(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Databases(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *MongoHandler) collections(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	db := r.URL.Query().Get("db")
	if db == "" {
		db = r.URL.Query().Get("database") // 与 find/insert 的 body 字段名对齐
	}
	list, err := h.mgr.Collections(r.Context(), cfg, db)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type mongoFindReq struct {
	Database   string `json:"database"`
	Collection string `json:"collection"`
	Filter     string `json:"filter"`
	Limit      int    `json:"limit"`
	Skip       int    `json:"skip"`
}

func (h *MongoHandler) find(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req mongoFindReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Limit <= 0 {
		req.Limit = 100
	}
	docs, err := h.mgr.Find(r.Context(), cfg, req.Database, req.Collection, req.Filter, req.Limit, req.Skip)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, docs)
}

type mongoDocReq struct {
	Database   string `json:"database"`
	Collection string `json:"collection"`
	Doc        string `json:"doc"`
	Filter     string `json:"filter"`
	Update     string `json:"update"`
}

func (h *MongoHandler) insert(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req mongoDocReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.InsertDoc(r.Context(), cfg, req.Database, req.Collection, req.Doc); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *MongoHandler) update(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req mongoDocReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.UpdateDoc(r.Context(), cfg, req.Database, req.Collection, req.Filter, req.Update); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *MongoHandler) delete(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req mongoDocReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.DeleteDoc(r.Context(), cfg, req.Database, req.Collection, req.Filter); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
