package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/sqlexec"
	"omni-console/engine/internal/store"
)

type compareSideReq struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table,omitempty"`
}

type resolvedCompareSide struct {
	cfg    *conn.ConnConfig
	req    compareSideReq
	connID string
	info   sqlexec.SchemaSide
}

func (h *DatabaseHandler) resolveCompareSide(defaultConnID string, req compareSideReq) (*resolvedCompareSide, error) {
	cid := strings.TrimSpace(req.ConnID)
	if cid == "" {
		cid = defaultConnID
	}
	base, err := h.conns.Get(cid)
	if err != nil {
		return nil, fmt.Errorf("连接不存在: %w", err)
	}
	if base.Category != conn.CategoryDatabase {
		return nil, fmt.Errorf("连接 %s 不是数据库连接", base.Name)
	}
	db := strings.TrimSpace(req.Database)
	schema := strings.TrimSpace(req.Schema)
	if base.Type == conn.TypeMySQL || base.Type == conn.TypeClickHouse {
		if db == "" {
			db = schema
		}
		if db == "" {
			db = base.Database
		}
	} else if db == "" {
		db = base.Database
	}
	if schema == "" {
		schema = defaultSchemaFor(base.Type, db)
	}
	ref := connWithRef(base, db, schema)
	return &resolvedCompareSide{
		cfg: ref, req: req, connID: cid,
		info: sqlexec.SchemaSide{
			ConnID: cid, ConnName: base.Name, DBType: string(base.Type),
			Database: db, Schema: schema,
		},
	}, nil
}

type schemaCompareReq struct {
	Source    compareSideReq `json:"source"`
	Target    compareSideReq `json:"target"`
	Table     string         `json:"table,omitempty"`
	DropExtra bool           `json:"dropExtra"`
}

func (h *DatabaseHandler) schemaCompare(w http.ResponseWriter, r *http.Request) {
	var req schemaCompareReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defaultID := r.PathValue("id")
	src, err := h.resolveCompareSide(defaultID, req.Source)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dst, err := h.resolveCompareSide(defaultID, req.Target)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tableFilter := strings.TrimSpace(req.Table)
	if tableFilter == "" {
		tableFilter = strings.TrimSpace(req.Source.Table)
	}
	res, err := h.exec.CompareSchemas(r.Context(), src.cfg, dst.cfg, src.info.Schema, dst.info.Schema, sqlexec.SchemaCompareOptions{
		Table: tableFilter, DropExtra: req.DropExtra,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	res.Source = src.info
	res.Target = dst.info
	res.Deployment.TargetConnID = dst.connID
	res.Deployment.TargetConnName = dst.info.ConnName
	res.Deployment.TargetDatabase = dst.info.Database
	res.Deployment.TargetSchema = dst.info.Schema
	writeJSON(w, http.StatusOK, res)
}

type schemaApplyReq struct {
	schemaCompareReq
	// ConfirmHighRisk 可选：明确允许删除对象（dropExtra/目标多出表）时传 true；不传由安全网关决定。
	ConfirmHighRisk bool `json:"confirmHighRisk,omitempty"`
}

type schemaApplyResult struct {
	Success    bool             `json:"success"`
	Applied    int              `json:"applied"`
	Total      int              `json:"total"`
	RolledBack bool             `json:"rolledBack"`
	Error      string           `json:"error,omitempty"`
	Results    []map[string]any `json:"results"`
}

func (h *DatabaseHandler) schemaCompareApply(w http.ResponseWriter, r *http.Request) {
	var req schemaApplyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defaultID := r.PathValue("id")
	src, err := h.resolveCompareSide(defaultID, req.Source)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dst, err := h.resolveCompareSide(defaultID, req.Target)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tableFilter := strings.TrimSpace(req.Table)
	if tableFilter == "" {
		tableFilter = strings.TrimSpace(req.Source.Table)
	}
	res, err := h.exec.CompareSchemas(r.Context(), src.cfg, dst.cfg, src.info.Schema, dst.info.Schema, sqlexec.SchemaCompareOptions{
		Table: tableFilter, DropExtra: req.DropExtra,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if res.Summary.Incompatible > 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("存在 %d 个不兼容对象，无法自动部署：%s", res.Summary.Incompatible, strings.Join(res.Deployment.Warnings, "；")))
		return
	}
	if len(res.Deployment.Statements) == 0 {
		writeJSON(w, http.StatusOK, schemaApplyResult{Success: true, Results: []map[string]any{}})
		return
	}
	if h.denyWriteAction(w, r, dst.cfg, "schema_sync", "high") {
		return
	}
	start := time.Now()
	applied, results, execErr := h.exec.ApplySchemaStatements(r.Context(), dst.cfg, res.Deployment.Statements)
	out := schemaApplyResult{
		Success: execErr == nil, Applied: applied, Total: len(res.Deployment.Statements),
		Results: results,
	}
	if execErr != nil {
		out.Error = execErr.Error()
	}
	if h.store != nil {
		detail := fmt.Sprintf("[结构同步] %s → %s：目标 %s.%s.%s，执行 %d/%d 条，耗时 %d ms",
			src.info.ConnName, dst.info.ConnName, dst.info.ConnID, dst.info.Database, dst.info.Schema,
			applied, len(res.Deployment.Statements), time.Since(start).Milliseconds())
		if execErr != nil {
			detail += "；错误: " + execErr.Error()
		}
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time: time.Now().Unix(), User: auditUser(r), Action: "ddl", Detail: truncate(detail, 2000),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type dataCompareReq struct {
	Source     compareSideReq `json:"source"`
	Target     compareSideReq `json:"target"`
	KeyColumns []string       `json:"keyColumns,omitempty"`
	MaxRows    int            `json:"maxRows,omitempty"`
	Keys       []string       `json:"keys,omitempty"` // apply 时选择的行（DataCompareRow.KeyID）
}

type dataCompareResult struct {
	Source sqlexec.SchemaSide `json:"source"`
	Target sqlexec.SchemaSide `json:"target"`
	*sqlexec.DataCompareResult
}

func (h *DatabaseHandler) runDataCompare(r *http.Request, req dataCompareReq, defaultID string) (*sqlexec.DataCompareResult, *resolvedCompareSide, *resolvedCompareSide, error) {
	src, err := h.resolveCompareSide(defaultID, req.Source)
	if err != nil {
		return nil, nil, nil, err
	}
	dst, err := h.resolveCompareSide(defaultID, req.Target)
	if err != nil {
		return nil, nil, nil, err
	}
	srcTable := strings.TrimSpace(req.Source.Table)
	dstTable := strings.TrimSpace(req.Target.Table)
	if dstTable == "" {
		dstTable = srcTable
	}
	res, err := h.exec.CompareTableData(r.Context(), src.cfg, dst.cfg, src.info.Schema, srcTable, dst.info.Schema, dstTable, req.KeyColumns, req.MaxRows)
	if err != nil {
		return nil, src, dst, err
	}
	return res, src, dst, nil
}

func (h *DatabaseHandler) dataCompare(w http.ResponseWriter, r *http.Request) {
	var req dataCompareReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, src, dst, err := h.runDataCompare(r, req, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, &dataCompareResult{Source: src.info, Target: dst.info, DataCompareResult: res})
}

type dataApplyResult struct {
	Source   sqlexec.SchemaSide         `json:"source"`
	Target   sqlexec.SchemaSide         `json:"target"`
	Selected int                        `json:"selected"`
	Compare  *sqlexec.DataCompareResult `json:"compare,omitempty"`
	Apply    *sqlexec.DataApplyResult   `json:"apply"`
}

func (h *DatabaseHandler) dataCompareApply(w http.ResponseWriter, r *http.Request) {
	var req dataCompareReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, src, dst, err := h.runDataCompare(r, req, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var selected []sqlexec.DataCompareRow
	if len(req.Keys) > 0 {
		keySet := map[string]bool{}
		for _, k := range req.Keys {
			keySet[k] = true
		}
		for _, row := range res.Rows {
			if keySet[row.KeyID] {
				selected = append(selected, row)
			}
		}
	} else {
		selected = res.Rows
	}
	if len(selected) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("没有选择要同步的差异行"))
		return
	}
	stmts := make([]string, 0, len(selected))
	for _, row := range selected {
		stmts = append(stmts, row.SQL)
	}
	if h.denyWriteAction(w, r, dst.cfg, "data_compare_sync", "medium") {
		return
	}
	start := time.Now()
	applyRes, aerr := h.exec.ApplyDataSyncStatements(r.Context(), dst.cfg, stmts)
	if aerr != nil {
		writeErr(w, http.StatusInternalServerError, aerr)
		return
	}
	if h.store != nil {
		detail := fmt.Sprintf("[数据对比同步] %s → %s：目标 %s.%s.%s，语句 %d，成功 %d，失败 %d，耗时 %d ms",
			src.info.ConnName, dst.info.ConnName, dst.info.ConnID, dst.info.Database, dst.info.Schema,
			applyRes.Total, applyRes.Applied, applyRes.Failed, time.Since(start).Milliseconds())
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time: time.Now().Unix(), User: auditUser(r), Action: "dml", Detail: truncate(detail, 2000),
		})
	}
	writeJSON(w, http.StatusOK, &dataApplyResult{
		Source: src.info, Target: dst.info, Selected: len(selected), Compare: res, Apply: applyRes,
	})
}
