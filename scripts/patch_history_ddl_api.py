# -*- coding: utf-8 -*-
"""ddl_history 按需把 JSON 快照拼回 DDL。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """	if list == nil {
		list = []*store.DDLHistoryRecord{}
	}
	writeJSON(w, http.StatusOK, list)
}""",
    """	if list == nil {
		list = []*store.DDLHistoryRecord{}
	}
	writeJSON(w, http.StatusOK, list)
}

// ddlHistoryDDL 把某条历史的结构快照（JSON）拼回可执行的 DDL。
// side=before|after，默认 before。
func (h *DatabaseHandler) ddlHistoryDDL(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeErr(w, http.StatusNotFound, errors.New("存储不可用"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	list, err := h.store.ListDDLHistory("", "", 1000)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var rec *store.DDLHistoryRecord
	for _, it := range list {
		if it.ID == id {
			rec = it
			break
		}
	}
	if rec == nil {
		writeErr(w, http.StatusNotFound, errors.New("记录不存在"))
		return
	}

	side := r.URL.Query().Get("side")
	if side == "" {
		side = "before"
	}
	raw := rec.BeforeJSON
	if side == "after" {
		raw = rec.AfterJSON
	}

	def, err := sqlexec.UnmarshalDefinition(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if def == nil {
		writeJSON(w, http.StatusOK, map[string]string{"ddl": ""})
		return
	}

	ddl, err := sqlexec.DefinitionToDDL(conn.ConnType(rec.DBType), def)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ddl": ddl})
}""",
    1,
)

s = s.replace(
    '\tmux.HandleFunc("GET /api/ddl-history", h.ddlHistory)',
    '\tmux.HandleFunc("GET /api/ddl-history", h.ddlHistory)\n'
    '\tmux.HandleFunc("GET /api/ddl-history/{id}/ddl", h.ddlHistoryDDL)',
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
