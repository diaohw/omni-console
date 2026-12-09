# -*- coding: utf-8 -*-
"""API 层：只读连接拦截 + DDL 审计 + 表 DDL 备份接口。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()

# ---- 1) imports ----
OLD_IMPORT = '''import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/sqlexec"
)'''
NEW_IMPORT = '''import (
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
)'''
assert OLD_IMPORT in s, "imports 未匹配"
s = s.replace(OLD_IMPORT, NEW_IMPORT, 1)

# ---- 2) struct + 构造函数 ----
OLD_STRUCT = '''// DatabaseHandler 数据库操作 HTTP API（SQL 执行 + 元数据浏览）。
type DatabaseHandler struct {
	exec  *sqlexec.Executor
	conns *conn.Service
}

// NewDatabaseHandler 构造数据库操作 Handler。
func NewDatabaseHandler(exec *sqlexec.Executor, conns *conn.Service) *DatabaseHandler {
	return &DatabaseHandler{exec: exec, conns: conns}
}'''
NEW_STRUCT = '''// DatabaseHandler 数据库操作 HTTP API（SQL 执行 + 元数据浏览）。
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
}'''
assert OLD_STRUCT in s, "struct 未匹配"
s = s.replace(OLD_STRUCT, NEW_STRUCT, 1)

# ---- 3) 路由 ----
s = s.replace(
    '\tmux.HandleFunc("GET /api/database/{id}/table/ddl", h.tableDDL)',
    '\tmux.HandleFunc("GET /api/database/{id}/table/ddl", h.tableDDL)\n'
    '\tmux.HandleFunc("POST /api/database/{id}/table/ddl/backup", h.backupTableDDL)',
    1,
)

# ---- 4) execSQL：只读拦截 + 审计 ----
OLD_EXEC = '''	result, err := h.exec.Exec(r.Context(), cfg, req.SQL, req.Database)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}'''
NEW_EXEC = '''	// 只读连接：拒绝任何非查询语句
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
}'''
assert OLD_EXEC in s, "execSQL 未匹配"
s = s.replace(OLD_EXEC, NEW_EXEC, 1)

# ---- 5) 备份接口 ----
BACKUP = '''
// backupTableDDL 备份指定表的建表语句到本地文件（保存结构前调用）。
func (h *DatabaseHandler) backupTableDDL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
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

	dir := filepath.Join(config.DefaultDir(), "ddl-backup", cfg.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	name := fmt.Sprintf("%s%s.%s.%s.sql",
		schema, map[bool]string{true: ".", false: ""}[schema != ""],
		table, time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(ddl), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}
'''
s = s.rstrip() + "\n" + BACKUP

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
