# -*- coding: utf-8 -*-
"""后端：实体化视图（PG pg_matviews）+ API。"""
import io

# ---------- 1) Dialect 接口 ----------
P1 = r"E:\Workspace\omni-console\engine\internal\dialect\dialect.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    "	Views(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error)",
    "	Views(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error)\n"
    "	// MaterializedViews 列出物化视图（PG）；其它方言返回空\n"
    "	MaterializedViews(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error)",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- 2) PG 实现 ----------
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\postgres.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.rstrip() + '''

// MaterializedViews 列出物化视图（pg_matviews）。
func (PostgresDialect) MaterializedViews(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	if schema == "" {
		schema = "public"
	}
	const query = `
SELECT m.schemaname, m.matviewname, m.ispopulated,
       pg_relation_size(format('%I.%I', m.schemaname, m.matviewname)) AS bytes
FROM pg_matviews m
WHERE m.schemaname = $1
ORDER BY m.matviewname`
	rows, err := db.QueryContext(ctx, query, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TableMeta
	for rows.Next() {
		var sch, name string
		var populated bool
		var bytes int64
		if err := rows.Scan(&sch, &name, &populated, &bytes); err != nil {
			return nil, err
		}
		comment := "物化视图"
		if !populated {
			comment = "物化视图（未填充）"
		}
		out = append(out, TableMeta{Schema: sch, Name: name, Type: "matview", Comment: comment, Rows: -1})
	}
	return out, rows.Err()
}
'''
io.open(P2, "w", encoding="utf-8").write(s2)

# ---------- 3) MySQL / DM 返回空 ----------
P3 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s3 = io.open(P3, encoding="utf-8").read()
s3 = s3.rstrip() + '''

// MaterializedViews MySQL 不支持物化视图。
func (MySQLDialect) MaterializedViews(_ context.Context, _ *sql.DB, _ string) ([]TableMeta, error) {
	return nil, nil
}
'''
io.open(P3, "w", encoding="utf-8").write(s3)

# ---------- 4) Executor ----------
P4 = r"E:\Workspace\omni-console\engine\internal\sqlexec\executor.go"
s4 = io.open(P4, encoding="utf-8").read()
s4 = s4.replace(
    "// Views 列出视图。",
    """// MaterializedViews 列出物化视图（PG）。
func (e *Executor) MaterializedViews(ctx context.Context, cfg *conn.ConnConfig, schema string) ([]dialect.TableMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.MaterializedViews(ctx, db, schema)
}

// Views 列出视图。""",
    1,
)
io.open(P4, "w", encoding="utf-8").write(s4)

# ---------- 5) API ----------
P5 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s5 = io.open(P5, encoding="utf-8").read()
s5 = s5.replace(
    '\tmux.HandleFunc("GET /api/database/{id}/views", h.views)',
    '\tmux.HandleFunc("GET /api/database/{id}/views", h.views)\n'
    '\tmux.HandleFunc("GET /api/database/{id}/matviews", h.matviews)',
    1,
)
s5 = s5.rstrip() + '''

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
'''
io.open(P5, "w", encoding="utf-8").write(s5)
print("ok")
