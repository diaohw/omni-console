# -*- coding: utf-8 -*-
"""新增 GET /api/dialects 能力表接口。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()

if '"/api/dialects"' not in s:
    s = s.replace(
        '\tmux.HandleFunc("GET /api/database/{id}/databases", h.databases)',
        '\tmux.HandleFunc("GET /api/dialects", h.dialects)\n'
        '\tmux.HandleFunc("GET /api/database/{id}/databases", h.databases)',
        1,
    )
    s = s.rstrip() + '''

// dialects 返回各方言的能力表（按 大类 → 类型 两层组织）。
// 前端据此决定树里显示哪些节点，新增方言时无需改前端。
func (h *DatabaseHandler) dialects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, dialect.Capabilities)
}
'''
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
