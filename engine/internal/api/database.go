package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/policy"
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

// denyWriteSQL 统一写入安全网关（SQL 入口）：
//  1. 使用 policy 分析器判断是否只读/风险级别（覆盖注释开头、多语句、CTE 写、EXPLAIN ANALYZE 等）
//  2. 只读连接：默认 403，需携带有效的临时解锁令牌 X-Omni-Unlock
//  3. 生产环境（extra.environment=production）或高危 SQL：要求一次性二次确认令牌 X-Omni-Confirm
//  4. 所有放行/拒绝的写入尝试写审计日志（不记录任何密码/密钥）
//
// 返回 true 表示请求已被拦截（响应已写出），调用方应立即 return。
func (h *DatabaseHandler) denyWriteSQL(w http.ResponseWriter, r *http.Request, cfg *conn.ConnConfig, action, sql string) bool {
	if cfg == nil {
		return false
	}
	risk, reason := "medium", ""
	if sql != "" {
		a := policy.Analyze(sql, string(cfg.Type))
		if a.ReadOnly {
			return false
		}
		risk = a.Risk
		reason = a.Reason
	}
	return enforceWriteGate(w, r, cfg, h.store, action, risk, reason, sql, sql)
}

// denyWriteAction 非 SQL 写入入口（行编辑、DDL 设计器、维护、权限、导入、同步等）统一守卫。
// risk 由入口自行标注（DDL/TRUNCATE 等传 high，其余 medium）。
func (h *DatabaseHandler) denyWriteAction(w http.ResponseWriter, r *http.Request, cfg *conn.ConnConfig, action, risk string) bool {
	if cfg == nil {
		return false
	}
	if risk == "" {
		risk = "medium"
	}
	return enforceWriteGate(w, r, cfg, h.store, action, risk, "非查询写入操作", "", "")
}

// issueUnlock 为只读连接签发短时解锁令牌（60s 或 300s），仅允许数据库类连接。
func (h *DatabaseHandler) issueUnlock(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cfg, err := h.conns.Get(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if !cfg.ReadOnly {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("该连接未开启只读模式，无需解锁"))
		return
	}
	var req struct {
		TTLSeconds int `json:"ttlSeconds"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	ttl := 60 * time.Second
	if req.TTLSeconds == 300 {
		ttl = 300 * time.Second
	}
	token, exp := policy.IssueUnlock(id, ttl)
	auditWriteGuardWithStore(r, cfg, h.store, "unlock", "issued", "medium", fmt.Sprintf("ttl=%ds", int(ttl.Seconds())), "")
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     token,
		"expiresAt": exp.Unix(),
		"ttl":       int(ttl.Seconds()),
	})
}

// lockConn 提前锁定只读连接：撤销该连接全部临时解锁令牌。
func (h *DatabaseHandler) lockConn(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cfg, err := h.conns.Get(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	policy.LockConnection(id, req.Token)
	auditWriteGuardWithStore(r, cfg, h.store, "lock", "locked", "low", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"locked": true})
}

// approveConfirm 把二次确认挑战兑换为一次性写入令牌；只有用户显式确认后前端才会调用。
func (h *DatabaseHandler) approveConfirm(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.conns.Get(id); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		ChallengeID string `json:"challengeId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	token, ok := policy.ApproveChallenge(id, req.ChallengeID)
	if !ok {
		writeErr(w, http.StatusGone, fmt.Errorf("确认已过期或无效，请重新发起操作"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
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
	mux.HandleFunc("POST /api/database/{id}/safety/unlock", h.issueUnlock)
	mux.HandleFunc("POST /api/database/{id}/safety/lock", h.lockConn)
	mux.HandleFunc("POST /api/database/{id}/safety/confirm", h.approveConfirm)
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
	// 跨连接/全对象结构对比与数据差异对比
	mux.HandleFunc("POST /api/database/{id}/schema-compare", h.schemaCompare)
	mux.HandleFunc("POST /api/database/{id}/schema-compare/apply", h.schemaCompareApply)
	mux.HandleFunc("POST /api/database/{id}/data-compare", h.dataCompare)
	mux.HandleFunc("POST /api/database/{id}/data-compare/apply", h.dataCompareApply)
	// 字段血缘与测试数据生成
	mux.HandleFunc("GET /api/database/{id}/lineage", h.columnLineage)
	mux.HandleFunc("POST /api/database/{id}/table/generate-data", h.generateTableData)
	mux.HandleFunc("POST /api/database/{id}/table/update", h.updateRow)
	mux.HandleFunc("POST /api/database/{id}/table/insert", h.insertRow)
	mux.HandleFunc("POST /api/database/{id}/table/insert-batch", h.insertBatch)
	mux.HandleFunc("POST /api/database/{id}/table/delete", h.deleteRow)
	mux.HandleFunc("POST /api/database/{id}/table/changes/preview", h.previewRowChanges)
	mux.HandleFunc("POST /api/database/{id}/table/changes/apply", h.applyRowChanges)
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

// targetDatabase 返回用于生产库范围判断的目标库：优先显式 body db，其次连接默认库。
func targetDatabase(cfg *conn.ConnConfig, db string) *conn.ConnConfig {
	db = strings.TrimSpace(db)
	if cfg == nil || db == "" || strings.EqualFold(db, strings.TrimSpace(cfg.Database)) {
		return cfg
	}
	cp := *cfg
	cp.Database = db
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
	if req.Limit < 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("limit 不能为负数（0 或不传表示不限制）"))
		return
	}
	if h.denyWriteSQL(w, r, targetDatabase(cfg, req.Database), "query", req.SQL) {
		return
	}
	h.auditReadOnlyQuery(r, cfg, req.SQL)
	result, err := h.exec.Query(r.Context(), unlockedReadOnlyConfig(r, cfg), req.SQL, req.Limit, req.Database)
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
	if h.denyWriteSQL(w, r, targetDatabase(cfg, req.Database), "exec", req.SQL) {
		return
	}

	result, err := h.exec.Exec(r.Context(), unlockedReadOnlyConfig(r, cfg), req.SQL, req.Database)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// DDL 审计
	if h.store != nil && policy.IsDDL(req.SQL, string(cfg.Type)) {
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: "ddl",
			Detail: truncate(fmt.Sprintf("[%s] %s", cfg.Name, req.SQL), 2000),
		})
	}

	writeJSON(w, http.StatusOK, result)
}

// auditUser 取当前操作者：只接受服务端鉴权中间件注入的身份（单机模式为 local）。
// 不再读取 X-Omni-User 请求头——那是客户端可以任意伪造的。
func auditUser(r *http.Request) string {
	return ActorFrom(r)
}

// baseConnID 取连接 ID 并剥掉 #db / #sc 上下文后缀，
// 与安全网关里的令牌绑定口径保持一致（解锁/确认令牌都绑定裸连接 ID）。
func baseConnID(cfg *conn.ConnConfig, r *http.Request) string {
	id := ""
	if cfg != nil {
		id = strings.TrimSpace(cfg.ID)
	}
	if id == "" && r != nil {
		id = r.PathValue("id")
	}
	if i := strings.Index(id, "#"); i > 0 {
		id = id[:i]
	}
	return id
}

// unlockedReadOnlyConfig 在请求携带有效的临时解锁令牌时，返回把 ReadOnly 置为 false 的配置副本。
// 只读连接默认在数据库侧也强制只读（见 sqlexec.readOnlySession），
// 用户显式解锁后必须放行写入，否则「解锁」就成了假功能。
// ForceWritable 让执行层显式把会话改回可写：只读是会话级状态，
// 连接池里可能还残留着上一次只读会话留下的 default_transaction_read_only。
func unlockedReadOnlyConfig(r *http.Request, cfg *conn.ConnConfig) *conn.ConnConfig {
	if cfg == nil || !cfg.ReadOnly || isMachineTokenRequest(r) {
		return cfg
	}
	if !policy.ValidateUnlock(baseConnID(cfg, r), r.Header.Get(policy.HeaderUnlock)) {
		return cfg
	}
	cp := *cfg
	cp.ReadOnly = false
	cp.ForceWritable = true
	return &cp
}

// auditReadOnlyQuery 记录只读连接上的查询。
// 只读连接是「只让看」的授权，谁在什么时候看了什么同样需要留痕，
// 否则只读授权一旦被滥用将完全无迹可查。写入审计条目只记连接与 SQL 摘要。
func (h *DatabaseHandler) auditReadOnlyQuery(r *http.Request, cfg *conn.ConnConfig, sql string) {
	if h.store == nil || cfg == nil || !cfg.ReadOnly {
		return
	}
	_ = h.store.AppendAudit(&store.AuditRecord{
		Time:   time.Now().Unix(),
		User:   auditUser(r),
		Action: "readonly_query",
		Detail: truncate(fmt.Sprintf("[%s] %s", cfg.Name, sql), 2000),
	})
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
