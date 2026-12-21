package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/config"
	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/sqlexec"
	"omni-console/engine/internal/store"
)

// DatabaseHandler 数据库操作 HTTP API（SQL 执行 + 元数据浏览）。
type DatabaseHandler struct {
	exec  *sqlexec.Executor
	conns *conn.Service
	store store.Store // 用于写 DDL 审计；可为 nil
}

// NewDatabaseHandler 构造数据库操作 Handler。
// st 用于记录 DDL 审计，可为 nil（不记录）。
func NewDatabaseHandler(exec *sqlexec.Executor, conns *conn.Service, st store.Store) *DatabaseHandler {
	return &DatabaseHandler{exec: exec, conns: conns, store: st}
}

// isReadStatement 判断是否只读语句（只读连接下放行）。
func isReadStatement(sql string) bool {
	s := strings.ToUpper(strings.TrimSpace(sql))
	for _, p := range []string{"SELECT", "WITH", "SHOW", "EXPLAIN", "DESCRIBE", "DESC", "VALUES", "TABLE "} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// isDDL 判断首条语句是否为结构变更（用于审计）。
func isDDL(sql string) bool {
	s := strings.ToUpper(strings.TrimSpace(sql))
	for _, p := range []string{"CREATE", "ALTER", "DROP", "TRUNCATE", "RENAME", "COMMENT", "GRANT", "REVOKE"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + " …"
}

// Register 注册数据库操作路由。
func (h *DatabaseHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/database/{id}/query", h.query)
	h.registerStream(mux)
	mux.HandleFunc("POST /api/database/{id}/exec", h.execSQL)
	mux.HandleFunc("GET /api/dialects", h.dialects)
	mux.HandleFunc("GET /api/database/{id}/databases", h.databases)
	mux.HandleFunc("GET /api/database/{id}/schemas", h.schemas)
	mux.HandleFunc("GET /api/database/{id}/tables", h.tables)
	mux.HandleFunc("GET /api/database/{id}/columns", h.columns)
	mux.HandleFunc("GET /api/database/{id}/views", h.views)
	mux.HandleFunc("GET /api/database/{id}/matviews", h.matviews)
	mux.HandleFunc("GET /api/database/{id}/indexes", h.indexes)
	mux.HandleFunc("GET /api/database/{id}/procedures", h.procedures)
	mux.HandleFunc("GET /api/database/{id}/foreignkeys", h.foreignKeys)
	mux.HandleFunc("GET /api/database/{id}/checks", h.checks)
	mux.HandleFunc("GET /api/database/{id}/triggers", h.triggers)
	mux.HandleFunc("GET /api/database/{id}/stats", h.stats)
	mux.HandleFunc("GET /api/database/{id}/table/data", h.tableData)
	mux.HandleFunc("GET /api/database/{id}/table/count", h.tableCount)
	mux.HandleFunc("GET /api/database/{id}/table/ddl", h.tableDDL)
	mux.HandleFunc("POST /api/database/{id}/table/ddl/backup", h.backupTableDDL)
	mux.HandleFunc("POST /api/database/{id}/table/alter", h.alterTable)
	mux.HandleFunc("POST /api/database/{id}/table/rename", h.renameTable)
	mux.HandleFunc("POST /api/database/{id}/table/duplicate", h.duplicateTable)
	mux.HandleFunc("GET /api/ddl-history", h.ddlHistory)
	mux.HandleFunc("GET /api/ddl-history/{id}/ddl", h.ddlHistoryDDL)
	mux.HandleFunc("GET /api/database/{id}/table/ddl/rebuild", h.rebuildTableDDL)
	mux.HandleFunc("GET /api/database/{id}/table/maintenance", h.maintenanceOps)
	mux.HandleFunc("POST /api/database/{id}/table/maintain", h.maintainTable)
	mux.HandleFunc("GET /api/database/{id}/privileges", h.privileges)
	mux.HandleFunc("POST /api/database/{id}/privileges", h.changePrivilege)
	mux.HandleFunc("GET /api/database/{id}/er", h.erDiagram)
	// ER 图布局：GET 读取 / PUT 保存 / DELETE 清空（一张图 = 连接 + 库.模式）
	mux.HandleFunc("GET /api/database/{id}/er/layout", h.erLayout)
	mux.HandleFunc("PUT /api/database/{id}/er/layout", h.erLayout)
	mux.HandleFunc("DELETE /api/database/{id}/er/layout", h.erLayout)
	// 数据库设计文档导出（md / html / docx）
	mux.HandleFunc("GET /api/database/{id}/schema-doc", h.schemaDoc)
	mux.HandleFunc("POST /api/database/{id}/table/compare", h.compareTable)
	mux.HandleFunc("POST /api/database/{id}/table/sync-data", h.syncTableData)
	mux.HandleFunc("POST /api/database/{id}/table/update", h.updateRow)
	mux.HandleFunc("POST /api/database/{id}/table/insert", h.insertRow)
	mux.HandleFunc("POST /api/database/{id}/table/delete", h.deleteRow)
}

type queryReq struct {
	SQL      string `json:"sql"`
	Limit    int    `json:"limit"`
	Database string `json:"database"` // 目标库（连接未设默认库时使用）
}

type execReq struct {
	SQL      string `json:"sql"`
	Database string `json:"database"`
}


// cfgWithDatabase 按 ?database= 参数切换到目标库（仅 PostgreSQL 需要重连）。
func cfgWithDatabase(r *http.Request, cfg *conn.ConnConfig) *conn.ConnConfig {
	db := r.URL.Query().Get("database")
	if db == "" || db == cfg.Database || cfg.Type != conn.TypePostgres {
		return cfg
	}
	cp := *cfg
	cp.Database = db
	cp.ID = cfg.ID + "#" + db
	return &cp
}

func (h *DatabaseHandler) query(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	var req queryReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result, err := h.exec.Query(r.Context(), cfg, req.SQL, req.Limit, req.Database)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *DatabaseHandler) execSQL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	var req execReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// 只读连接：拒绝任何非查询语句
	if cfg.ReadOnly && !isReadStatement(req.SQL) {
		writeErr(w, http.StatusForbidden,
			errors.New("该连接为只读模式，禁止执行写操作（可在连接编辑页关闭只读）"))
		return
	}

	result, err := h.exec.Exec(r.Context(), cfg, req.SQL, req.Database)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// DDL 审计
	if h.store != nil && isDDL(req.SQL) {
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: "ddl",
			Detail: truncate(fmt.Sprintf("[%s] %s", cfg.Name, req.SQL), 2000),
		})
	}

	writeJSON(w, http.StatusOK, result)
}

// auditUser 取当前操作者（cluster 模式由鉴权中间件注入，其余为 local）。
func auditUser(r *http.Request) string {
	if u := r.Header.Get("X-Omni-User"); u != "" {
		return u
	}
	return "local"
}

func (h *DatabaseHandler) databases(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Databases(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) schemas(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Schemas(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) tables(w http.ResponseWriter, r *http.Request) {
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
	list, err := h.exec.Tables(r.Context(), cfg, schema)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) columns(w http.ResponseWriter, r *http.Request) {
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
	list, err := h.exec.Columns(r.Context(), cfg, schema, table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) views(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Views(r.Context(), cfg, r.URL.Query().Get("schema"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) indexes(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Indexes(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) procedures(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Procedures(r.Context(), cfg, r.URL.Query().Get("schema"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) foreignKeys(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.ForeignKeys(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) stats(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	info, err := h.exec.Stats(r.Context(), cfg)
	if err != nil {
		// 连不上目标库属于「下游不可用」，不是引擎故障：回 502 并带上可读原因，
		// 前端据此降级成概览里的一行提示，而不是把 HTTP 500 弹成错误。
		log.Printf("[stats] 连接 %s 统计失败: %v", cfg.ID, err)
		if dialect.IsConnectErr(err) {
			writeErr(w, http.StatusBadGateway, fmt.Errorf("无法连接到数据库：%w", err))
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *DatabaseHandler) checks(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Checks(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) triggers(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Triggers(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) tableDDL(w http.ResponseWriter, r *http.Request) {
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
	ddl, err := h.exec.TableDDL(r.Context(), cfg, schema, table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ddl": ddl})
}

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
		"schema":     schema,
		"table":      table,
		"dbType":     string(cfg.Type),
		"original":   original,
		"originalErr": errString(origErr),
		"rebuilt":    rebuilt,
		"definition": def,
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// matviews 列出物化视图（PG）。
func (h *DatabaseHandler) matviews(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.MaterializedViews(r.Context(), cfg, r.URL.Query().Get("schema"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if list == nil {
		list = []dialect.TableMeta{}
	}
	writeJSON(w, http.StatusOK, list)
}

// dialects 返回各方言的能力表（按 大类 → 类型 两层组织）。
// 前端据此决定树里显示哪些节点，新增方言时无需改前端。
func (h *DatabaseHandler) dialects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, dialect.Capabilities)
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

// resolveConn 取连接配置并套用 ?database= / ?schema=。
func (h *DatabaseHandler) resolveConn(w http.ResponseWriter, r *http.Request) (*conn.ConnConfig, bool) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return nil, false
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	return cfg, true
}

// reqDBName 取目标库名。
func reqDBName(r *http.Request, cfg *conn.ConnConfig) string {
	if db := r.URL.Query().Get("database"); db != "" {
		return db
	}
	return cfg.Database
}
