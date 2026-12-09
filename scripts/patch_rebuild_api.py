# -*- coding: utf-8 -*-
"""新增 GET /table/ddl/rebuild：返回原始 DDL 与「用采集数据重建」的 DDL，便于对比。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    '\tmux.HandleFunc("GET /api/ddl-history", h.ddlHistory)',
    '\tmux.HandleFunc("GET /api/ddl-history", h.ddlHistory)\n'
    '\tmux.HandleFunc("GET /api/database/{id}/table/ddl/rebuild", h.rebuildTableDDL)',
    1,
)

HANDLER = '''
// rebuildTableDDL 返回「数据库原生 DDL」与「用采集数据重建的 DDL」，用于校验采集完整性。
func (h *DatabaseHandler) rebuildTableDDL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)

	schema := r.URL.Query().Get("schema")
	table := r.URL.Query().Get("table")
	if table == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 table 参数"))
		return
	}

	original, origErr := h.exec.TableDDL(r.Context(), cfg, schema, table)
	if origErr != nil {
		original = ""
	}

	def, err := h.exec.SnapshotTable(r.Context(), cfg, schema, table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	rebuilt, err := sqlexec.DefinitionToDDL(cfg.Type, def)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"schema":     schema,
		"table":      table,
		"dbType":     string(cfg.Type),
		"original":   original,
		"originalErr": errString(origErr),
		"rebuilt":    rebuilt,
		"definition": def,
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
'''

s = s.rstrip() + "\n" + HANDLER
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
