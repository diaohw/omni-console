package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"omni-console/engine/internal/sqlexec"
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
	if table == "" {
		writeErr(w, http.StatusBadRequest, errMissingTable)
		return
	}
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
	Schema   string         `json:"schema"`
	Table    string         `json:"table"`
	Set      map[string]any `json:"set"`
	Defaults []string       `json:"defaults"`
	Where    map[string]any `json:"where"`
	Columns  []string       `json:"columns"`
	Values   []any          `json:"values"`
}

type tableChangesReq struct {
	Schema  string              `json:"schema"`
	Table   string              `json:"table"`
	Changes []sqlexec.RowChange `json:"changes"`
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
	if h.denyWriteAction(w, r, cfg, "table_update", "medium") {
		return
	}
	var req rowEditReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result, err := h.exec.UpdateRowDefaults(r.Context(), cfg, req.Schema, req.Table, req.Set, req.Defaults, req.Where)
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
	if h.denyWriteAction(w, r, cfg, "table_insert", "medium") {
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
	if h.denyWriteAction(w, r, cfg, "table_delete", "medium") {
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

// previewRowChanges 生成待提交变更的 SQL 预览（只读、不执行写入、不走写网关）。
func (h *DatabaseHandler) previewRowChanges(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	var req tableChangesReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	preview, err := h.exec.PreviewRowChanges(cfg, req.Schema, req.Table, req.Changes)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

// applyRowChanges 批量应用行级变更：事务型数据库整体提交/回滚，ClickHouse 返回逐项结果。
func (h *DatabaseHandler) applyRowChanges(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	var req tableChangesReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// 先用纯预览做参数/标识符校验，避免写入网关放行后才发现请求非法
	if _, err := h.exec.PreviewRowChanges(cfg, req.Schema, req.Table, req.Changes); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if h.denyWriteAction(w, r, cfg, "table_batch", "medium") {
		return
	}
	result, err := h.exec.ApplyRowChanges(r.Context(), cfg, req.Schema, req.Table, req.Changes)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
