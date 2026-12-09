# -*- coding: utf-8 -*-
"""handler 层：conn_id 用原始 ID、记录 database、去掉备份路径。"""
import io

# ---- ddl.go：移除 BackupPath ----
P0 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s0 = io.open(P0, encoding="utf-8").read()
s0 = s0.replace(
    """	// BackupPath 内部字段：执行前的备份文件路径（不接受客户端传入）
	BackupPath string `json:"-"`

""",
    "",
)
s0 = s0.replace(
    """	Affected   int64    `json:"affected"`
	// BackupPath 执行前备份的原结构文件路径（新建表为空）
	BackupPath string `json:"backupPath,omitempty"`
}""",
    """	Affected   int64    `json:"affected"`
}""",
)
io.open(P0, "w", encoding="utf-8").write(s0)

# ---- api/database.go ----
P1 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s1 = io.open(P1, encoding="utf-8").read()

OLD = '''	start := time.Now()

	// 执行前：抓取原结构快照并落盘备份（表已存在时）
	beforeDDL := ""
	if !req.Create {
		if ddl, derr := h.exec.TableDDL(r.Context(), cfg, req.Schema, req.Table); derr == nil {
			beforeDDL = ddl
			if p, berr := saveDDLBackup(cfg.ID, req.Schema, req.Table, ddl); berr == nil {
				req.BackupPath = p
			} else {
				log.Printf("[alter] 备份失败: %v", berr)
			}
		}
	}

	res, err := h.exec.AlterTable(r.Context(), cfg, &req, r.URL.Query().Get("database"))
	if res != nil {
		res.BackupPath = req.BackupPath
	}

	// 写入 ddl_history：同时保留「变更前 DDL」与「本次执行的 SQL」（失败也记录）
	if h.store != nil {
		action := "alter"
		if req.Create {
			action = "create"
		}
		rec := &store.DDLHistoryRecord{
			Time:       time.Now().Unix(),
			User:       auditUser(r),
			ConnID:     cfg.ID,
			ConnName:   cfg.Name,
			Schema:     req.Schema,
			Table:      req.Table,
			Action:     action,
			BeforeDDL:  beforeDDL,
			OK:         err == nil,
			DurationMs: time.Since(start).Milliseconds(),
			BackupPath: req.BackupPath,
		}
		if res != nil {
			rec.Statements = strings.Join(res.Statements, ";\\n")
		}
		if err != nil {
			rec.Error = err.Error()
		}
		_ = h.store.AppendDDLHistory(rec)
	}'''

NEW = '''	start := time.Now()

	// 连接 ID 用「原始 ID」（cfg 可能被 cfgWithDatabase 改写成 id#库名）
	rawConnID := r.PathValue("id")
	dbName := r.URL.Query().Get("database")
	if dbName == "" {
		dbName = cfg.Database
	}

	// 执行前：抓取原结构快照（写入 ddl_history 的 before_ddl）
	beforeDDL := ""
	if !req.Create {
		if ddl, derr := h.exec.TableDDL(r.Context(), cfg, req.Schema, req.Table); derr == nil {
			beforeDDL = ddl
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
			BeforeDDL:  beforeDDL,
			OK:         err == nil,
			DurationMs: time.Since(start).Milliseconds(),
		}
		if res != nil {
			rec.Statements = strings.Join(res.Statements, ";\\n")
		}
		if err != nil {
			rec.Error = err.Error()
		}
		_ = h.store.AppendDDLHistory(rec)
	}'''

assert OLD in s1, "alter handler 未匹配"
s1 = s1.replace(OLD, NEW, 1)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---- sqlite.go：老库补 database_name 列 ----
P2 = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    '\t_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")',
    '\t_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT \'\'")',
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)

print("ok")
