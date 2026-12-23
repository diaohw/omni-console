// Package api 提供连接管理相关的 HTTP API，供 Web 端与桌面端（经代理）调用。
package api

import (
	"encoding/json"
	"net/http"
	"reflect"

	"omni-console/engine/internal/conn"
)

// Handler 连接管理 HTTP API。
type Handler struct {
	conns *conn.Service
}

// NewHandler 构造连接管理 Handler。
func NewHandler(conns *conn.Service) *Handler {
	return &Handler{conns: conns}
}

// Register 注册连接管理相关路由（Go 1.22 方法+路径模式）。
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/connections", h.list)
	mux.HandleFunc("GET /api/connections/{id}", h.get)
	mux.HandleFunc("POST /api/connections", h.create)
	mux.HandleFunc("PUT /api/connections/{id}", h.update)
	mux.HandleFunc("DELETE /api/connections/{id}", h.delete)
	mux.HandleFunc("POST /api/connections/test", h.test)

	mux.HandleFunc("GET /api/groups", h.listGroups)
	mux.HandleFunc("POST /api/groups", h.createGroup)
	mux.HandleFunc("PUT /api/groups/{id}", h.updateGroup)
	mux.HandleFunc("PUT /api/groups/order", h.reorderGroups)
	mux.HandleFunc("DELETE /api/groups/{id}", h.deleteGroup)
}

func (h *Handler) list(w http.ResponseWriter, _ *http.Request) {
	list, err := h.conns.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// 任何返回给客户端的连接配置都必须是脱敏深拷贝（不含明文/密文密钥）。
	masked := make([]*conn.ConnConfig, 0, len(list))
	for _, cfg := range list {
		masked = append(masked, cfg.Masked())
	}
	writeJSON(w, http.StatusOK, masked)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg.Masked())
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var cfg conn.ConnConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.conns.Save(&cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg.Masked())
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var cfg conn.ConnConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cfg.ID = r.PathValue("id")
	if err := h.conns.Save(&cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg.Masked())
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.conns.Delete(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) listGroups(w http.ResponseWriter, _ *http.Request) {
	groups, err := h.conns.ListGroups()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

func (h *Handler) createGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		ParentID string `json:"parentId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := h.conns.CreateGroup(req.Name, req.ParentID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (h *Handler) updateGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := h.conns.UpdateGroup(r.PathValue("id"), req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (h *Handler) reorderGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ParentID string   `json:"parentId"`
		IDs      []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.conns.ReorderGroups(req.ParentID, req.IDs); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) deleteGroup(w http.ResponseWriter, r *http.Request) {
	if err := h.conns.DeleteGroup(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) test(w http.ResponseWriter, r *http.Request) {
	var cfg conn.ConnConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.conns.Test(r.Context(), &cfg); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "连接成功",
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	// nil slice 会被序列化为 JSON null，前端直接 .length 会崩溃；统一转为空数组。
	if v != nil {
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			v = reflect.MakeSlice(rv.Type(), 0, 0).Interface()
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
