# -*- coding: utf-8 -*-
"""让「模式（schema）」真正生效：执行前 SET search_path。"""
import io

# ---------- 1) ConnConfig 加 Schema ----------
P1 = r"E:\Workspace\omni-console\engine\internal\conn\config.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    "	ReadOnly         bool            `json:\"readOnly,omitempty\"`         // 只读连接",
    "	ReadOnly         bool            `json:\"readOnly,omitempty\"`         // 只读连接\n"
    "	// Schema 运行时默认模式（不持久化）：PostgreSQL 执行前 SET search_path\n"
    "	Schema string `json:\"schema,omitempty\"`",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- 2) Executor.session 处理 schema ----------
P2 = r"E:\Workspace\omni-console\engine\internal\sqlexec\executor.go"
s2 = io.open(P2, encoding="utf-8").read()

OLD = """	db, err := e.GetDB(cfg)
	if err != nil {
		return nil, nil, err
	}
	want := \"\"
	if len(database) > 0 {
		want = database[0]
	}"""
NEW = """	db, err := e.GetDB(cfg)
	if err != nil {
		return nil, nil, err
	}

	// 模式（PostgreSQL schema）：绑定单连接后 SET search_path，
	// 这样 SQL 里的裸表名（无 schema 前缀）也能命中目标模式。
	if cfg.Schema != "" && cfg.Type == conn.TypePostgres {
		if c, cerr := db.Conn(ctx); cerr == nil {
			stmt := `SET search_path TO \"` + strings.ReplaceAll(cfg.Schema, `\"`, `\"\"`) + `\"`
			if _, uerr := c.ExecContext(ctx, stmt); uerr == nil {
				return c, func() { _ = c.Close() }, nil
			}
			_ = c.Close()
		}
	}

	want := \"\"
	if len(database) > 0 {
		want = database[0]
	}"""
assert OLD in s2, "session 锚点未匹配"
s2 = s2.replace(OLD, NEW, 1)
io.open(P2, "w", encoding="utf-8").write(s2)

# ---------- 3) API：query / exec 读取 ?schema= ----------
P3 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s3 = io.open(P3, encoding="utf-8").read()

cnt = s3.count("cfg = cfgWithDatabase(r, cfg)")
s3 = s3.replace(
    "cfg = cfgWithDatabase(r, cfg)",
    'cfg = cfgWithDatabase(r, cfg)\n\tif sc := r.URL.Query().Get("schema"); sc != "" {\n\t\tcfg.Schema = sc\n\t}',
)
io.open(P3, "w", encoding="utf-8").write(s3)
print("cfgWithDatabase 处数:", cnt)
