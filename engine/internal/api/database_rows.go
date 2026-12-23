package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

func (h *DatabaseHandler) tableData(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	schema := r.URL.Query().Get("schema")
	table := r.URL.Query().Get("table")
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	// filters: JSON 对象，形如 {"username":"admin","id":"1"}
	var filters map[string]string
	if raw := r.URL.Query().Get("filters"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &filters)
	}
	data, err := h.exec.PageTable(r.Context(), cfg, schema, table, offset, limit, filters, r.URL.Query().Get("where"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

// tableCount 精确统计单表行数（按需调用；表列表的「行数」列只展示估算值，不自动走这里）。
func (h *DatabaseHandler) tableCount(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	schema := r.URL.Query().Get("schema")
	if schema != "" {
		cfg.Schema = schema
	}
	table := r.URL.Query().Get("table")
	if table == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("缺少 table 参数"))
		return
	}
	n, err := h.exec.CountRows(r.Context(), cfg, schema, table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"count": n})
}

type rowEditReq struct {
	Schema  string         `json:"schema"`
	Table   string         `json:"table"`
	Set     map[string]any `json:"set"`
	Where   map[string]any `json:"where"`
	Columns []string       `json:"columns"`
	Values  []any          `json:"values"`
}

func (h *DatabaseHandler) updateRow(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("该连接为只读模式，禁止修改数据"))
		return
	}
	var req rowEditReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result, err := h.exec.UpdateRow(r.Context(), cfg, req.Schema, req.Table, req.Set, req.Where)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *DatabaseHandler) insertRow(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("该连接为只读模式，禁止修改数据"))
		return
	}
	var req rowEditReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result, err := h.exec.InsertRow(r.Context(), cfg, req.Schema, req.Table, req.Columns, req.Values)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *DatabaseHandler) deleteRow(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("该连接为只读模式，禁止修改数据"))
		return
	}
	var req rowEditReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result, err := h.exec.DeleteRow(r.Context(), cfg, req.Schema, req.Table, req.Where)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

var errMissingTable = errors.New("缺少 table 参数")
