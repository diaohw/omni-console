# -*- coding: utf-8 -*-
"""alterTable 写入 ddl_history，并新增查询接口。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()

# 路由
s = s.replace(
    '\tmux.HandleFunc("POST /api/database/{id}/table/alter", h.alterTable)',
    '\tmux.HandleFunc("POST /api/database/{id}/table/alter", h.alterTable)\n'
    '\tmux.HandleFunc("GET /api/ddl-history", h.ddlHistory)',
    1,
)

# handler 改造
OLD = '''	// 执行前备份原结构（表已存在时）；备份失败不阻塞，但会记录日志
	if !req.Create {
		if ddl, derr := h.exec.TableDDL(r.Context(), cfg, req.Schema, req.Table); derr == nil {
			if p, berr := saveDDLBackup(cfg.ID, req.Schema, req.Table, ddl); berr == nil {
				req.BackupPath = p
			} else {
				log.Printf("[alter] 备份失败: %v", berr)
			}
		}
	}

	res, err := h.exec.AlterTable(r.Context(), cfg, &req, r.URL.Query().Get("database"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res.BackupPath = req.BackupPath'''

NEW = '''	start := time.Now()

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
	}

	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}'''

assert OLD in s, "alter handler 未匹配"
s = s.replace(OLD, NEW, 1)

HANDLER = '''
// ddlHistory 查询表结构变更历史（含变更前 DDL 与执行的 SQL）。
func (h *DatabaseHandler) ddlHistory(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := h.store.ListDDLHistory(
		r.URL.Query().Get("connId"),
		r.URL.Query().Get("table"),
		limit,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if list == nil {
		list = []*store.DDLHistoryRecord{}
	}
	writeJSON(w, http.StatusOK, list)
}
'''

s = s.rstrip() + "\n" + HANDLER
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
