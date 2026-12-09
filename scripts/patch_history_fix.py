# -*- coding: utf-8 -*-
"""ddl_history：加 database_name、去掉 backup_path、conn_id 存原始 ID。"""
import io

# ---------------- store.go ----------------
P1 = r"E:\Workspace\omni-console\engine\internal\store\store.go"
s1 = io.open(P1, encoding="utf-8").read()

s1 = s1.replace(
    """	User       string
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
}""",
    """	User string
	// ConnID 连接 ID（稳定主键，不含库名）
	ConnID string
	// ConnName 当时的连接名快照（连接改名后历史仍显示旧名）
	ConnName string
	// Database 目标库名（PostgreSQL 一个连接下可有多个库）
	Database string
	Schema   string
	Table    string
	Action   string // create / alter
	BeforeDDL  string // 变更前的建表语句（新建表为空）
	Statements string // 实际执行的 SQL（多条以 ; 换行分隔）
	OK         bool
	Error      string
	DurationMs int64
}""",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------------- sqlite.go ----------------
P2 = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s2 = io.open(P2, encoding="utf-8").read()

# 1) 两处建表：backup_path -> database_name
s2 = s2.replace(
    """    conn_name   TEXT NOT NULL DEFAULT '',
    schema_name TEXT NOT NULL DEFAULT '',""",
    """    conn_name   TEXT NOT NULL DEFAULT '',
    database_name TEXT NOT NULL DEFAULT '',
    schema_name TEXT NOT NULL DEFAULT '',""",
)
s2 = s2.replace(
    """    duration_ms INTEGER NOT NULL DEFAULT 0,
    backup_path TEXT NOT NULL DEFAULT ''
);""",
    """    duration_ms INTEGER NOT NULL DEFAULT 0
);""",
)
s2 = s2.replace(
    """    duration_ms BIGINT NOT NULL DEFAULT 0,
    backup_path TEXT NOT NULL DEFAULT ''
);""",
    """    duration_ms BIGINT NOT NULL DEFAULT 0
);""",
)

# 2) 列清单
s2 = s2.replace(
    '''const ddlHistoryColumns = `id,ts,"user",conn_id,conn_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms,backup_path`''',
    '''const ddlHistoryColumns = `id,ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms`''',
)

# 3) INSERT
s2 = s2.replace(
    '''	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms,backup_path)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Schema, r.Table, r.Action,
		r.BeforeDDL, r.Statements, ok, r.Error, r.DurationMs, r.BackupPath,
	)''',
    '''	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Database, r.Schema, r.Table, r.Action,
		r.BeforeDDL, r.Statements, ok, r.Error, r.DurationMs,
	)''',
)

# 4) Scan
s2 = s2.replace(
    """		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Schema,
			&r.Table, &r.Action, &r.BeforeDDL, &r.Statements, &ok, &r.Error,
			&r.DurationMs, &r.BackupPath); err != nil {""",
    """		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Database,
			&r.Schema, &r.Table, &r.Action, &r.BeforeDDL, &r.Statements, &ok, &r.Error,
			&r.DurationMs); err != nil {""",
)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
