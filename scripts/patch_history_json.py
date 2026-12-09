# -*- coding: utf-8 -*-
"""ddl_history：before_ddl/after_ddl -> before_json/after_json，并记录 db_type。"""
import io

# ---------------- store.go ----------------
P1 = r"E:\Workspace\omni-console\engine\internal\store\store.go"
s1 = io.open(P1, encoding="utf-8").read()

s1 = s1.replace(
    '''	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Action   string `json:"action"`    // create / alter
	BeforeDDL  string `json:"beforeDdl"`  // 变更前的建表语句（新建表为空）
	Statements string `json:"statements"` // 实际执行的 SQL（多条以 ; 换行分隔）''',
    '''	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Action   string `json:"action"` // create / alter
	// DBType 数据库类型（mysql / postgresql / dm）
	DBType string `json:"dbType"`
	// BeforeJSON 变更前的表结构快照（TableDefinition JSON，新建表为空）
	BeforeJSON string `json:"beforeJson"`
	// AfterJSON 变更后的表结构快照（仅成功时采集）
	AfterJSON  string `json:"afterJson"`
	Statements string `json:"statements"` // 实际执行的 SQL（多条以 ; 换行分隔）''',
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------------- sqlite.go ----------------
P2 = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s2 = io.open(P2, encoding="utf-8").read()

# 建表（SQLite）
s2 = s2.replace(
    """    action      TEXT NOT NULL DEFAULT 'alter',
    before_ddl  TEXT NOT NULL DEFAULT '',
    statements  TEXT NOT NULL DEFAULT '',""",
    """    action      TEXT NOT NULL DEFAULT 'alter',
    db_type     TEXT NOT NULL DEFAULT '',
    before_json TEXT NOT NULL DEFAULT '',
    after_json  TEXT NOT NULL DEFAULT '',
    statements  TEXT NOT NULL DEFAULT '',""",
)
# 建表（PG）同上（文本一致，已一并替换）

# 列清单
s2 = s2.replace(
    '''const ddlHistoryColumns = `id,ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,result,duration_ms`''',
    '''const ddlHistoryColumns = `id,ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,db_type,before_json,after_json,statements,result,duration_ms`''',
)

# INSERT
s2 = s2.replace(
    '''	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,result,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Database, r.Schema, r.Table, r.Action,
		r.BeforeDDL, r.Statements, result, r.DurationMs,
	)''',
    '''	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,db_type,before_json,after_json,statements,result,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Database, r.Schema, r.Table, r.Action,
		r.DBType, r.BeforeJSON, r.AfterJSON, r.Statements, result, r.DurationMs,
	)''',
)

# Scan
s2 = s2.replace(
    """		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Database,
			&r.Schema, &r.Table, &r.Action, &r.BeforeDDL, &r.Statements, &r.Result,
			&r.DurationMs); err != nil {""",
    """		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Database,
			&r.Schema, &r.Table, &r.Action, &r.DBType, &r.BeforeJSON, &r.AfterJSON,
			&r.Statements, &r.Result, &r.DurationMs); err != nil {""",
)

# 老库迁移：补三列
s2 = s2.replace(
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT \'\'")\n',
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT \'\'")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT \'\'")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT \'\'")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT \'\'")\n',
)

io.open(P2, "w", encoding="utf-8").write(s2)

# ---------------- api/database.go ----------------
P3 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s3 = io.open(P3, encoding="utf-8").read()

s3 = s3.replace(
    """	// 执行前：抓取原结构快照（写入 ddl_history 的 before_ddl）
	beforeDDL := ""
	if !req.Create {
		if ddl, derr := h.exec.TableDDL(r.Context(), cfg, req.Schema, req.Table); derr == nil {
			beforeDDL = ddl
		}
	}""",
    """	// 执行前：采集原结构快照（结构化 JSON，可按需拼回 DDL）
	beforeJSON := ""
	if !req.Create {
		if def, derr := h.exec.SnapshotTable(r.Context(), cfg, req.Schema, req.Table); derr == nil {
			beforeJSON = sqlexec.MarshalDefinition(def)
		}
	}""",
    1,
)

s3 = s3.replace(
    """			Action:     action,
			BeforeDDL:  beforeDDL,""",
    """			Action:     action,
			DBType:     string(cfg.Type),
			BeforeJSON: beforeJSON,""",
    1,
)

s3 = s3.replace(
    """		if res != nil {
			rec.Statements = strings.Join(res.Statements, ";\\n")
		}""",
    """		if res != nil {
			rec.Statements = strings.Join(res.Statements, ";\\n")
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
		}""",
    1,
)

io.open(P3, "w", encoding="utf-8").write(s3)
print("ok")
