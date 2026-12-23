package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"omni-console/engine/internal/dialect"
)

// maintenanceOps 返回当前连接支持的表维护操作（前端据此渲染右键子菜单）。
func (h *DatabaseHandler) maintenanceOps(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	// 只读连接不展示维护入口（优化/合并等操作会写入表数据目录）
	if cfg.ReadOnly {
		writeJSON(w, http.StatusOK, map[string]any{"ops": []dialect.MaintenanceOp{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ops": dialect.MaintenanceOpsOf(cfg.Type),
	})
}

type maintainReq struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Op     string `json:"op"`
}

// maintainTable 执行表维护（优化/分析/检查/修复等），返回每条语句的结果表。
// 这类语句在 MySQL 下会返回结果集（Table/Op/Msg_type/Msg_text），
// 所以优先按查询跑；拿不到结果集时退回执行并返回影响行数。
func (h *DatabaseHandler) maintainTable(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("该连接为只读模式，禁止执行表维护"))
		return
	}
	var req maintainReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Table == "" {
		writeErr(w, http.StatusBadRequest, errMissingTable)
		return
	}
	if !dialect.MaintenanceSupported(cfg.Type, req.Op) {
		writeErr(w, http.StatusBadRequest, errors.New("当前连接不支持该维护操作"))
		return
	}

	stmts, err := dialect.BuildMaintenance(cfg.Type, req.Op, req.Schema, req.Table)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	type stmtResult struct {
		SQL       string   `json:"sql"`
		Columns   []string `json:"columns"`
		Rows      [][]any  `json:"rows"`
		Affected  int64    `json:"affected"`
		ElapsedMs int64    `json:"elapsedMs"`
		Error     string   `json:"error,omitempty"`
	}

	start := time.Now()
	results := make([]stmtResult, 0, len(stmts))
	for _, sqlText := range stmts {
		st := time.Now()
		item := stmtResult{SQL: sqlText}
		if rs, qerr := h.exec.Query(r.Context(), cfg, sqlText, 100); qerr == nil {
			for _, c := range rs.Columns {
				item.Columns = append(item.Columns, c.Name)
			}
			item.Rows = rs.Rows
		} else {
			res, eerr := h.exec.Exec(r.Context(), cfg, sqlText)
			if eerr != nil {
				item.Error = eerr.Error()
			} else {
				item.Affected = res.Affected
			}
		}
		item.ElapsedMs = time.Since(st).Milliseconds()
		results = append(results, item)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"statements": results,
		"elapsedMs":  time.Since(start).Milliseconds(),
	})
}
