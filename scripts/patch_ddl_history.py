# -*- coding: utf-8 -*-
"""新增 ddl_history 表：记录「更新前的建表 DDL」+「实际执行的 SQL」。"""
import io

# ---------------- store.go ----------------
P1 = r"E:\Workspace\omni-console\engine\internal\store\store.go"
s1 = io.open(P1, encoding="utf-8").read()

s1 = s1.replace(
    """// DBConnectionRecord 数据库连接的完整配置（独立表 db_connection，1:1 关联 connection.id）。""",
    """// DDLHistoryRecord 表结构变更历史（独立表 ddl_history）。
// 同时保存「变更前的建表语句」与「本次实际执行的 SQL」，便于审计与回滚。
type DDLHistoryRecord struct {
	ID         int64
	Time       int64  // unix 秒
	User       string
	ConnID     string
	ConnName   string
	Schema     string
	Table      string
	Action     string // create / alter
	BeforeDDL  string // 变更前的建表语句（新建表为空）
	Statements string // 实际执行的 SQL（多条以 ; 换行分隔）
	OK         bool
	Error      string
	DurationMs int64
	BackupPath string
}

// DBConnectionRecord 数据库连接的完整配置（独立表 db_connection，1:1 关联 connection.id）。""",
    1,
)

s1 = s1.replace(
    "	ListAudits() ([]*AuditRecord, error)\n	AppendAudit(r *AuditRecord) error",
    "	ListAudits() ([]*AuditRecord, error)\n	AppendAudit(r *AuditRecord) error\n\n"
    "	// ---- DDL 变更历史 ----\n"
    "	AppendDDLHistory(r *DDLHistoryRecord) error\n"
    "	ListDDLHistory(connID, table string, limit int) ([]*DDLHistoryRecord, error)",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------------- sqlite.go ----------------
P2 = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s2 = io.open(P2, encoding="utf-8").read()

# SQLite 建表
s2 = s2.replace(
    """CREATE TABLE IF NOT EXISTS audit (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    time   INTEGER NOT NULL,
    user   TEXT NOT NULL,
    action TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);""",
    """CREATE TABLE IF NOT EXISTS audit (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    time   INTEGER NOT NULL,
    user   TEXT NOT NULL,
    action TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS ddl_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts          INTEGER NOT NULL DEFAULT 0,
    "user"      TEXT NOT NULL DEFAULT '',
    conn_id     TEXT NOT NULL DEFAULT '',
    conn_name   TEXT NOT NULL DEFAULT '',
    schema_name TEXT NOT NULL DEFAULT '',
    table_name  TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL DEFAULT 'alter',
    before_ddl  TEXT NOT NULL DEFAULT '',
    statements  TEXT NOT NULL DEFAULT '',
    ok          INTEGER NOT NULL DEFAULT 1,
    error       TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER NOT NULL DEFAULT 0,
    backup_path TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_ddl_history_target ON ddl_history(conn_id, schema_name, table_name, ts);""",
    1,
)

# PG 建表
s2 = s2.replace(
    """CREATE TABLE IF NOT EXISTS audit (
    id     BIGSERIAL PRIMARY KEY,
    time   BIGINT NOT NULL,
    "user" TEXT NOT NULL,
    action TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);""",
    """CREATE TABLE IF NOT EXISTS audit (
    id     BIGSERIAL PRIMARY KEY,
    time   BIGINT NOT NULL,
    "user" TEXT NOT NULL,
    action TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS ddl_history (
    id          BIGSERIAL PRIMARY KEY,
    ts          BIGINT NOT NULL DEFAULT 0,
    "user"      TEXT NOT NULL DEFAULT '',
    conn_id     TEXT NOT NULL DEFAULT '',
    conn_name   TEXT NOT NULL DEFAULT '',
    schema_name TEXT NOT NULL DEFAULT '',
    table_name  TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL DEFAULT 'alter',
    before_ddl  TEXT NOT NULL DEFAULT '',
    statements  TEXT NOT NULL DEFAULT '',
    ok          INTEGER NOT NULL DEFAULT 1,
    error       TEXT NOT NULL DEFAULT '',
    duration_ms BIGINT NOT NULL DEFAULT 0,
    backup_path TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_ddl_history_target ON ddl_history(conn_id, schema_name, table_name, ts);""",
    1,
)

# 实现方法（追加到文件末尾）
IMPL = '''
// ---- DDL 变更历史 ----

const ddlHistoryColumns = `id,ts,"user",conn_id,conn_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms,backup_path`

func (s *SQLStore) AppendDDLHistory(r *DDLHistoryRecord) error {
	ok := 0
	if r.OK {
		ok = 1
	}
	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms,backup_path)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Schema, r.Table, r.Action,
		r.BeforeDDL, r.Statements, ok, r.Error, r.DurationMs, r.BackupPath,
	)
	return err
}

// ListDDLHistory 按时间倒序返回变更历史；connID / table 为空表示不过滤。
func (s *SQLStore) ListDDLHistory(connID, table string, limit int) ([]*DDLHistoryRecord, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q := "SELECT " + ddlHistoryColumns + " FROM ddl_history WHERE 1=1"
	args := []any{}
	if connID != "" {
		q += " AND conn_id = ?"
		args = append(args, connID)
	}
	if table != "" {
		q += " AND table_name = ?"
		args = append(args, table)
	}
	q += " ORDER BY ts DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*DDLHistoryRecord
	for rows.Next() {
		var r DDLHistoryRecord
		var ok int
		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Schema,
			&r.Table, &r.Action, &r.BeforeDDL, &r.Statements, &ok, &r.Error,
			&r.DurationMs, &r.BackupPath); err != nil {
			return nil, err
		}
		r.OK = ok != 0
		out = append(out, &r)
	}
	return out, rows.Err()
}
'''
s2 = s2.rstrip() + "\n" + IMPL
io.open(P2, "w", encoding="utf-8").write(s2)

# ---------------- swappable.go ----------------
P3 = r"E:\Workspace\omni-console\engine\internal\store\swappable.go"
s3 = io.open(P3, encoding="utf-8").read()
s3 = s3.replace(
    """func (s *Swappable) AppendAudit(r *AuditRecord) error {
	return s.Current().AppendAudit(r)
}""",
    """func (s *Swappable) AppendAudit(r *AuditRecord) error {
	return s.Current().AppendAudit(r)
}

func (s *Swappable) AppendDDLHistory(r *DDLHistoryRecord) error {
	return s.Current().AppendDDLHistory(r)
}

func (s *Swappable) ListDDLHistory(connID, table string, limit int) ([]*DDLHistoryRecord, error) {
	return s.Current().ListDDLHistory(connID, table, limit)
}""",
    1,
)
io.open(P3, "w", encoding="utf-8").write(s3)

print("ok")
