package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"omni-console/engine/internal/sqlexec"
)

type compareReq struct {
	Source    sqlexec.TableRef `json:"source"`
	Target    sqlexec.TableRef `json:"target"`
	DropExtra bool             `json:"dropExtra"`
}

// compareTable 结构对比：源表结构 → 目标表结构，返回差异清单与可执行的 ALTER 预览。
func (h *DatabaseHandler) compareTable(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	var req compareReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Source.Table == "" || req.Target.Table == "" {
		writeErr(w, http.StatusBadRequest, errors.New("源表与目标表都要指定"))
		return
	}

	src, err := h.exec.SnapshotTable(r.Context(), cfg, req.Source.Schema, req.Source.Table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	dst, err := h.exec.SnapshotTable(r.Context(), cfg, req.Target.Schema, req.Target.Table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	res := sqlexec.DiffDefinitions(src, dst, req.DropExtra)
	stmts, berr := sqlexec.BuildAlterStatements(cfg.Type, res.Alter)
	if berr != nil {
		// 生成语句失败不影响差异展示，前端仍能看到清单
		stmts = []string{}
	}
	res.Preview = stmts
	writeJSON(w, http.StatusOK, res)
}

// syncTableData 数据同步：按主键/指定键列把源表数据写入目标表。
func (h *DatabaseHandler) syncTableData(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	if cfg.ReadOnly && !isDryRun(r) {
		writeErr(w, http.StatusForbidden, errors.New("只读连接，禁止写入目标表"))
		return
	}
	var req sqlexec.SyncDataReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := h.exec.SyncData(r.Context(), cfg, &req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// isDryRun 预检请求（只生成语句不落库）不碰数据，只读连接也放行。
func isDryRun(r *http.Request) bool {
	return r.URL.Query().Get("dryRun") == "1"
}
