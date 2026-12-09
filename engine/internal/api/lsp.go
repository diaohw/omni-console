package api

import (
	"net/http"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/lsp"
	"omni-console/engine/internal/sqlexec"
)

// LSPHandler 把 SQL 语言服务挂在 WebSocket 上：/ws/lsp/{id}?db=xxx。
// 一个连接（编辑器）对应一个 lsp.Server 实例，进程内运行，不开子进程。
type LSPHandler struct {
	conns *conn.Service
	exec  *sqlexec.Executor
}

// NewLSPHandler 构造 LSP Handler。
func NewLSPHandler(conns *conn.Service, exec *sqlexec.Executor) *LSPHandler {
	return &LSPHandler{conns: conns, exec: exec}
}

// Register 注册 WebSocket 路由。
func (h *LSPHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /ws/lsp/{id}", h.serve)
}

func (h *LSPHandler) serve(w http.ResponseWriter, r *http.Request) {
	connID := r.PathValue("id")
	cfg, err := h.conns.Get(connID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	db := r.URL.Query().Get("db")
	if db == "" {
		db = cfg.Database
	}
	ws, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	lsp.NewServer(h.conns, h.exec, connID, db).Serve(ws)
}