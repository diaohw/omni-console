package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/config"
	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/sqlexec"
	"omni-console/engine/internal/store"
)

// backupTableDDL 备份指定表的建表语句到本地文件（保存结构前调用）。
func (h *DatabaseHandler) backupTableDDL(w http.ResponseWriter, r *http.Request) {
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
		writeErr(w, http.StatusBadRequest, errors.New("缺少 table 参数"))
		return
	}

	ddl, err := h.exec.TableDDL(r.Context(), cfg, schema, table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	path, err := saveDDLBackup(cfg.ID, schema, table, ddl)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}

// saveDDLBackup 把建表语句写入本地备份目录，返回文件路径。
func saveDDLBackup(connID, schema, table, ddl string) (string, error) {
	dir := filepath.Join(config.DefaultDir(), "ddl-backup", connID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	prefix := ""
	if schema != "" {
		prefix = schema + "."
	}
	name := fmt.Sprintf("%s%s.%s.sql", prefix, table, time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(ddl), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// alterTable 接收结构化变更（字段/索引/外键/检查/触发器/注释），
// 由后端按连接类型生成 SQL 并执行——前端不传任何 SQL。
func (h *DatabaseHandler) alterTable(w http.ResponseWriter, r *http.Request) {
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
		writeErr(w, http.StatusForbidden, errors.New("该连接为只读模式，禁止修改表结构"))
		return
	}

	var req sqlexec.TableAlterReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	start := time.Now()

	// 连接 ID 用「原始 ID」（cfg 可能被 cfgWithDatabase 改写成 id#库名）
	rawConnID := r.PathValue("id")
	dbName := r.URL.Query().Get("database")
	if dbName == "" {
		dbName = cfg.Database
	}

	// 执行前：采集原结构快照（结构化 JSON，可按需拼回 DDL）
	beforeJSON := ""
	if !req.Create {
		if def, derr := h.exec.SnapshotTable(r.Context(), cfg, req.Schema, req.Table); derr == nil {
			beforeJSON = sqlexec.MarshalDefinition(def)
		}
	}

	res, err := h.exec.AlterTable(r.Context(), cfg, &req, r.URL.Query().Get("database"))

	// 写入 ddl_history：同时保留「变更前 DDL」与「本次执行的 SQL」（失败也记录）
	if h.store != nil {
		action := "alter"
		if req.Create {
			action = "create"
		}
		rec := &store.DDLHistoryRecord{
			Time:       time.Now().Unix(),
			User:       auditUser(r),
			ConnID:     rawConnID,
			ConnName:   cfg.Name,
			Database:   dbName,
			Schema:     req.Schema,
			Table:      req.Table,
			Action:     action,
			DBType:     string(cfg.Type),
			BeforeJSON: beforeJSON,
			Result:     store.ResultOK,
			DurationMs: time.Since(start).Milliseconds(),
		}
		if res != nil {
			rec.Statements = strings.Join(res.Statements, ";\n")
		}
		// 成功后采集变更后的结构（失败时表未变，留空）
		if err == nil && !req.Create {
			if def, derr := h.exec.SnapshotTable(r.Context(), cfg, req.Schema, req.Table); derr == nil {
				rec.AfterJSON = sqlexec.MarshalDefinition(def)
			}
		} else if err == nil && req.Create {
			if def, derr := h.exec.SnapshotTable(r.Context(), cfg, req.Schema, req.Table); derr == nil {
				rec.AfterJSON = sqlexec.MarshalDefinition(def)
			}
		}
		if err != nil {
			msg := err.Error()
			if strings.TrimSpace(msg) == "" {
				msg = "failed"
			}
			rec.Result = msg
		}
		_ = h.store.AppendDDLHistory(rec)
	}

	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	// DDL 审计
	if h.store != nil && len(res.Statements) > 0 {
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: "ddl",
			Detail: truncate(fmt.Sprintf("[%s] %s.%s: %s", cfg.Name, req.Schema, req.Table,
				strings.Join(res.Statements, "; ")), 2000),
		})
	}

	writeJSON(w, http.StatusOK, res)
}

// ddlHistory 查询表结构变更历史（含变更前 DDL 与执行的 SQL）。
func (h *DatabaseHandler) ddlHistory(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := h.store.ListDDLHistory(
		r.URL.Query().Get("connId"),
		r.URL.Query().Get("table"),
		limit,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if list == nil {
		list = []*store.DDLHistoryRecord{}
	}
	writeJSON(w, http.StatusOK, list)
}

// ddlHistoryDDL 把某条历史的结构快照（JSON）拼回可执行的 DDL。
// side=before|after，默认 before。
func (h *DatabaseHandler) ddlHistoryDDL(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeErr(w, http.StatusNotFound, errors.New("存储不可用"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	list, err := h.store.ListDDLHistory("", "", 1000)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var rec *store.DDLHistoryRecord
	for _, it := range list {
		if it.ID == id {
			rec = it
			break
		}
	}
	if rec == nil {
		writeErr(w, http.StatusNotFound, errors.New("记录不存在"))
		return
	}

	side := r.URL.Query().Get("side")
	if side == "" {
		side = "before"
	}
	raw := rec.BeforeJSON
	if side == "after" {
		raw = rec.AfterJSON
	}

	def, err := sqlexec.UnmarshalDefinition(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if def == nil {
		writeJSON(w, http.StatusOK, map[string]string{"ddl": ""})
		return
	}

	ddl, err := sqlexec.DefinitionToDDL(conn.ConnType(rec.DBType), def)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ddl": ddl})
}

// rebuildTableDDL 返回「数据库原生 DDL」与「用采集数据重建的 DDL」，用于校验采集完整性。
func (h *DatabaseHandler) rebuildTableDDL(w http.ResponseWriter, r *http.Request) {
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
		writeErr(w, http.StatusBadRequest, errors.New("缺少 table 参数"))
		return
	}

	original, origErr := h.exec.TableDDL(r.Context(), cfg, schema, table)
	if origErr != nil {
		original = ""
	}

	def, err := h.exec.SnapshotTable(r.Context(), cfg, schema, table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	rebuilt, err := sqlexec.DefinitionToDDL(cfg.Type, def)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"schema":      schema,
		"table":       table,
		"dbType":      string(cfg.Type),
		"original":    original,
		"originalErr": errString(origErr),
		"rebuilt":     rebuilt,
		"definition":  def,
	})
}

// renameTableReq 重命名表请求。
type renameTableReq struct {
	Schema  string `json:"schema"`
	Table   string `json:"table"`
	NewName string `json:"newName"`
}

// renameTable 重命名表（SQL 由后端按方言生成）。
func (h *DatabaseHandler) renameTable(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	var req renameTableReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("只读连接，禁止结构变更"))
		return
	}
	dbName := reqDBName(r, cfg)
	res, err := h.exec.RenameTable(r.Context(), cfg, req.Schema, req.Table, req.NewName, dbName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// duplicateTableReq 复制表请求。
type duplicateTableReq struct {
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	NewName  string `json:"newName"`
	WithData bool   `json:"withData"`
}

// duplicateTable 复制表结构与数据（SQL 由后端按方言生成）。
func (h *DatabaseHandler) duplicateTable(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	var req duplicateTableReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("只读连接，禁止结构变更"))
		return
	}
	dbName := reqDBName(r, cfg)
	res, err := h.exec.DuplicateTable(r.Context(), cfg, req.Schema, req.Table, req.NewName, req.WithData, dbName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
