package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/sqlexec"
)

// connWithRef 基于连接配置复制出目标库/模式上下文；不修改原连接对象。
func connWithRef(base *conn.ConnConfig, database, schema string) *conn.ConnConfig {
	if base == nil {
		return nil
	}
	cp := *base
	if database != "" && database != cp.Database && cp.Type != conn.TypeDM {
		cp.Database = database
		cp.ID = cp.ID + "#db#" + database
	}
	if schema != "" && schema != cp.Schema {
		cp.Schema = schema
		cp.ID = cp.ID + "#sc#" + schema
	}
	return &cp
}

// columnLineage GET /api/database/{id}/lineage?database=&schema=
func (h *DatabaseHandler) columnLineage(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	db := r.URL.Query().Get("database")
	schema := r.URL.Query().Get("schema")
	if cfg.Type == conn.TypeMySQL || cfg.Type == conn.TypeClickHouse {
		if db == "" {
			db = schema
		}
		if db == "" {
			db = cfg.Database
		}
	}
	if schema == "" {
		schema = defaultSchemaFor(cfg.Type, db)
	}
	ref := connWithRef(cfg, db, schema)
	res, err := h.exec.ColumnLineage(r.Context(), ref, schema)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type generateDataReq struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Rows     int    `json:"rows"`
	Seed     int64  `json:"seed"`
	Apply    bool   `json:"apply"`
}

type generateDataResult struct {
	Table       string                      `json:"table"`
	Schema      string                      `json:"schema"`
	Columns     []string                    `json:"columns"`
	ColumnTypes []string                    `json:"columnTypes"`
	Rows        []sqlexec.GeneratedRow      `json:"rows"`
	SQL         []string                    `json:"sql"`
	Seed        int64                       `json:"seed"`
	Applied     bool                        `json:"applied"`
	Inserted    int                         `json:"inserted"`
	Result      *sqlexec.ApplyChangesResult `json:"result,omitempty"`
	Warnings    []string                    `json:"warnings,omitempty"`
}

// generateTableData POST /api/database/{id}/table/generate-data
// 生成测试数据预览；apply=true 时先走写安全网关再批量写入。
func (h *DatabaseHandler) generateTableData(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req generateDataReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Table == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("缺少表名"))
		return
	}
	if req.Rows <= 0 {
		req.Rows = 10
	}
	if req.Rows > 5000 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("单次最多生成 5000 行"))
		return
	}
	db := req.Database
	schema := req.Schema
	if cfg.Type == conn.TypeMySQL || cfg.Type == conn.TypeClickHouse {
		if db == "" {
			db = schema
		}
		if db == "" {
			db = cfg.Database
		}
	}
	if schema == "" {
		schema = defaultSchemaFor(cfg.Type, db)
	}
	ref := connWithRef(cfg, db, schema)
	data, err := h.exec.GenerateTableRows(r.Context(), ref, schema, req.Table, req.Rows, req.Seed)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	stmts, err := sqlexec.BuildGeneratedInsertSQL(ref.Type, schema, req.Table, data)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	res := &generateDataResult{
		Table: req.Table, Schema: schema, Columns: data.Columns, ColumnTypes: data.ColumnTypes,
		Rows: data.Rows, SQL: stmts, Seed: data.Seed,
	}
	// 生成列/自增列提示
	if len(data.Columns) == 0 {
		res.Warnings = append(res.Warnings, "该表没有可生成的普通列")
	}
	if !req.Apply {
		writeJSON(w, http.StatusOK, res)
		return
	}
	if h.denyWriteAction(w, r, ref, "generate_data", "medium") {
		return
	}
	// 复用批量行变更接口：逐行插入，事务型数据库整体提交
	changes := make([]sqlexec.RowChange, 0, len(data.Rows))
	for _, row := range data.Rows {
		vals := make([]any, len(row))
		copy(vals, row)
		changes = append(changes, sqlexec.RowChange{
			Kind: "insert", Columns: data.Columns, Values: vals,
		})
	}
	applyRes, err := h.exec.ApplyRowChanges(r.Context(), ref, schema, req.Table, changes)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	res.Applied = applyRes.Success
	res.Inserted = applyRes.Applied
	res.Result = applyRes
	if !applyRes.Success {
		res.Warnings = append(res.Warnings, fmt.Sprintf("写入未全部成功：已应用 %d，失败 %d，累计 %d 行", applyRes.Applied, applyRes.Failed, applyRes.Total))
	}
	writeJSON(w, http.StatusOK, res)
}
