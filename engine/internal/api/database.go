package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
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
	mux.HandleFunc("POST /api/database/{id}/table/insert-batch", h.insertBatch)
	mux.HandleFunc("POST /api/database/{id}/table/delete", h.deleteRow)
	// 库级导入 / 导出（Navicat 式「转储 SQL 文件」「运行 SQL 文件」）
	mux.HandleFunc("POST /api/database/{id}/export/sql", h.exportSQL)
	// 表数据导出（多表聚合 / 单表，引擎侧流式生成 csv、xlsx、json、xml、html、sql）
	mux.HandleFunc("POST /api/database/{id}/export/data", h.exportData)
	mux.HandleFunc("POST /api/database/{id}/import/sql", h.importSQL)
	// 导入 / 导出的实时进度（SSE，按 taskId 订阅）
	mux.HandleFunc("GET /api/database/{id}/transfer/progress", h.transferProgressStream)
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
	// 只读连接：拒绝任何非查询语句（与 exec 入口保持同一套约束，
	// 避免通过 query/stream 入口执行 ALTER/INSERT 等写语句绕过只读保护）
	if cfg.ReadOnly && !isReadStatement(req.SQL) {
		writeErr(w, http.StatusForbidden,
			errors.New("该连接为只读模式，禁止执行写操作（可在连接编辑页关闭只读）"))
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

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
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
