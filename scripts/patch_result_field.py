# -*- coding: utf-8 -*-
"""ddl_history：ok + error 合并为 result（成功=ok，失败=原因）。"""
import io

# ---------------- store.go ----------------
P1 = r"E:\Workspace\omni-console\engine\internal\store\store.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    '''	BeforeDDL  string `json:"beforeDdl"`  // 变更前的建表语句（新建表为空）
	Statements string `json:"statements"` // 实际执行的 SQL（多条以 ; 换行分隔）
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
	DurationMs int64  `json:"durationMs"`
}''',
    '''	BeforeDDL  string `json:"beforeDdl"`  // 变更前的建表语句（新建表为空）
	Statements string `json:"statements"` // 实际执行的 SQL（多条以 ; 换行分隔）
	// Result 执行结果：成功为 "ok"，失败为失败原因（如 PG 原始报错）
	Result     string `json:"result"`
	DurationMs int64  `json:"durationMs"`
}

// ResultOK 成功标识。
const ResultOK = "ok"''',
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------------- sqlite.go ----------------
P2 = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s2 = io.open(P2, encoding="utf-8").read()

# 1) 两处建表：ok + error -> result
s2 = s2.replace(
    """    statements  TEXT NOT NULL DEFAULT '',
    ok          INTEGER NOT NULL DEFAULT 1,
    error       TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER NOT NULL DEFAULT 0
);""",
    """    statements  TEXT NOT NULL DEFAULT '',
    result      TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER NOT NULL DEFAULT 0
);""",
)
s2 = s2.replace(
    """    statements  TEXT NOT NULL DEFAULT '',
    ok          INTEGER NOT NULL DEFAULT 1,
    error       TEXT NOT NULL DEFAULT '',
    duration_ms BIGINT NOT NULL DEFAULT 0
);""",
    """    statements  TEXT NOT NULL DEFAULT '',
    result      TEXT NOT NULL DEFAULT '',
    duration_ms BIGINT NOT NULL DEFAULT 0
);""",
)

# 2) 列清单
s2 = s2.replace(
    '''const ddlHistoryColumns = `id,ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms`''',
    '''const ddlHistoryColumns = `id,ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,result,duration_ms`''',
)

# 3) INSERT
s2 = s2.replace(
    '''	ok := 0
	if r.OK {
		ok = 1
	}
	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,ok,error,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Database, r.Schema, r.Table, r.Action,
		r.BeforeDDL, r.Statements, ok, r.Error, r.DurationMs,
	)''',
    '''	result := r.Result
	if result == "" {
		result = ResultOK
	}
	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,result,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Database, r.Schema, r.Table, r.Action,
		r.BeforeDDL, r.Statements, result, r.DurationMs,
	)''',
)

# 4) Scan
s2 = s2.replace(
    """		var ok int
		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Database,
			&r.Schema, &r.Table, &r.Action, &r.BeforeDDL, &r.Statements, &ok, &r.Error,
			&r.DurationMs); err != nil {
			return nil, err
		}
		r.OK = ok != 0""",
    """		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Database,
			&r.Schema, &r.Table, &r.Action, &r.BeforeDDL, &r.Statements, &r.Result,
			&r.DurationMs); err != nil {
			return nil, err
		}""",
)

# 5) 老库迁移：加 result 并回填
s2 = s2.replace(
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT \'\'")\n\n\tnow := time.Now().UTC().Format(timeLayout)',
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT \'\'")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT \'\'")\n'
    '\t// 用旧的 ok/error 回填 result（列不存在时报错忽略）\n'
    '\t_, _ = s.Exec("UPDATE ddl_history SET result = \'ok\' WHERE result = \'\' AND ok = 1")\n'
    '\t_, _ = s.Exec("UPDATE ddl_history SET result = error WHERE result = \'\' AND ok = 0 AND error != \'\'")\n'
    '\t_, _ = s.Exec("UPDATE ddl_history SET result = \'failed\' WHERE result = \'\'")\n\n'
    '\tnow := time.Now().UTC().Format(timeLayout)',
)

io.open(P2, "w", encoding="utf-8").write(s2)

# ---------------- api/database.go ----------------
P3 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s3 = io.open(P3, encoding="utf-8").read()
s3 = s3.replace(
    """			OK:         err == nil,
			DurationMs: time.Since(start).Milliseconds(),
		}
		if res != nil {
			rec.Statements = strings.Join(res.Statements, ";\\n")
		}
		if err != nil {
			rec.Error = err.Error()
		}""",
    """			Result:     store.ResultOK,
			DurationMs: time.Since(start).Milliseconds(),
		}
		if res != nil {
			rec.Statements = strings.Join(res.Statements, ";\\n")
		}
		if err != nil {
			msg := err.Error()
			if strings.TrimSpace(msg) == "" {
				msg = "failed"
			}
			rec.Result = msg
		}""",
    1,
)
io.open(P3, "w", encoding="utf-8").write(s3)

print("ok")
