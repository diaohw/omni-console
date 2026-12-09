# -*- coding: utf-8 -*-
"""B：/table/rename 与 /table/duplicate 接口。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()

if '"/api/database/{id}/table/rename"' not in s:
    s = s.replace(
        '\tmux.HandleFunc("POST /api/database/{id}/table/alter", h.alterTable)',
        '\tmux.HandleFunc("POST /api/database/{id}/table/alter", h.alterTable)\n'
        '\tmux.HandleFunc("POST /api/database/{id}/table/rename", h.renameTable)\n'
        '\tmux.HandleFunc("POST /api/database/{id}/table/duplicate", h.duplicateTable)',
        1,
    )

    s = s.rstrip() + '''

// renameTableReq 重命名表请求。
type renameTableReq struct {
	Schema  string `json:"schema"`
	Table   string `json:"table"`
	NewName string `json:"newName"`
}

// renameTable 重命名表（SQL 由后端按方言生成）。
func (h *DatabaseHandler) renameTable(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	var req renameTableReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("只读连接，禁止结构变更"))
		return
	}
	dbName := reqDBName(r, cfg)
	res, err := h.exec.RenameTable(r.Context(), cfg, req.Schema, req.Table, req.NewName, dbName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// duplicateTableReq 复制表请求。
type duplicateTableReq struct {
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	NewName  string `json:"newName"`
	WithData bool   `json:"withData"`
}

// duplicateTable 复制表结构与数据（SQL 由后端按方言生成）。
func (h *DatabaseHandler) duplicateTable(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	var req duplicateTableReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("只读连接，禁止结构变更"))
		return
	}
	dbName := reqDBName(r, cfg)
	res, err := h.exec.DuplicateTable(r.Context(), cfg, req.Schema, req.Table, req.NewName, req.WithData, dbName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// resolveConn 取连接配置并套用 ?database= / ?schema=。
func (h *DatabaseHandler) resolveConn(w http.ResponseWriter, r *http.Request) (*conn.ConnConfig, bool) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return nil, false
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	return cfg, true
}

// reqDBName 取目标库名。
func reqDBName(r *http.Request, cfg *conn.ConnConfig) string {
	if db := r.URL.Query().Get("database"); db != "" {
		return db
	}
	return cfg.Database
}
'''
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
