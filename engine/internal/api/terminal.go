package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	"omni-console/engine/internal/conn"
	sshx "omni-console/engine/internal/ssh"
)

var wsUpgrader = websocket.Upgrader{
	CheckOrigin: func(_ *http.Request) bool { return true },
}

// TerminalHandler WebSocket 终端：xterm.js ↔ SSH pty 双向流。
type TerminalHandler struct {
	mgr   *sshx.Manager
	conns *conn.Service
}

// NewTerminalHandler 构造终端 Handler。
func NewTerminalHandler(mgr *sshx.Manager, conns *conn.Service) *TerminalHandler {
	return &TerminalHandler{mgr: mgr, conns: conns}
}

// Register 注册终端 WebSocket 路由。
func (h *TerminalHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /ws/terminal/{id}", h.terminal)
}

type resizeMsg struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (h *TerminalHandler) terminal(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}

	session, err := h.mgr.NewSession(cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer session.Close()

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", 40, 120, modes); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := session.Shell(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	ws, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()

	// 转发远程输出（stdout + stderr）→ websocket
	go pipeToWS(ws, stdout)
	go pipeToWS(ws, stderr)

	// websocket → stdin（含 resize 消息）
	for {
		_, msg, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var rm resizeMsg
		if json.Unmarshal(msg, &rm) == nil && rm.Type == "resize" {
			_ = session.WindowChange(rm.Rows, rm.Cols)
			continue
		}
		_, _ = stdin.Write(msg)
	}
}

func pipeToWS(ws *websocket.Conn, r io.Reader) {
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			_ = ws.WriteMessage(websocket.TextMessage, buf[:n])
		}
		if err != nil {
			return
		}
	}
}
