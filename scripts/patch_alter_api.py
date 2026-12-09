# -*- coding: utf-8 -*-
"""新增 POST /table/alter：前端只传结构化变更，后端生成并执行 SQL。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()

# 路由
s = s.replace(
    '\tmux.HandleFunc("POST /api/database/{id}/table/ddl/backup", h.backupTableDDL)',
    '\tmux.HandleFunc("POST /api/database/{id}/table/ddl/backup", h.backupTableDDL)\n'
    '\tmux.HandleFunc("POST /api/database/{id}/table/alter", h.alterTable)',
    1,
)

HANDLER = '''
// alterTable 接收结构化变更（字段/索引/外键/检查/触发器/注释），
// 由后端按连接类型生成 SQL 并执行——前端不传任何 SQL。
func (h *DatabaseHandler) alterTable(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)

	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("该连接为只读模式，禁止修改表结构"))
		return
	}

	var req sqlexec.TableAlterReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	res, err := h.exec.AlterTable(r.Context(), cfg, &req, r.URL.Query().Get("database"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	// DDL 审计
	if h.store != nil && len(res.Statements) > 0 {
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: "ddl",
			Detail: truncate(fmt.Sprintf("[%s] %s.%s: %s", cfg.Name, req.Schema, req.Table,
				strings.Join(res.Statements, "; ")), 2000),
		})
	}

	writeJSON(w, http.StatusOK, res)
}
'''

s = s.rstrip() + "\n" + HANDLER

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
