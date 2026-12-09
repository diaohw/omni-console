# -*- coding: utf-8 -*-
"""给表级 API 增加 ?database= 支持（PostgreSQL 跨库）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
src = io.open(P, encoding="utf-8").read()

HELPER = '''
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
'''

marker = "func (h *DatabaseHandler) query("
if marker in src:
    src = src.replace(marker, HELPER + "\n" + marker, 1)
else:
    raise SystemExit("未找到插入锚点")

OLD = '''	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
'''
NEW = '''	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
'''

n = src.count(OLD)
src = src.replace(OLD, NEW)
io.open(P, "w", encoding="utf-8").write(src)
print("patched handlers:", n)
