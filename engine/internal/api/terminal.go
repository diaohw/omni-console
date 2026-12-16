package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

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

// errorFrame 下发给前端的控制帧。Fatal=true 表示认证/握手等确定性失败，
// 前端应停止自动重连，只保留手动重连入口；false 视为瞬时断线，可按原策略重试。
type errorFrame struct {
	Type    string `json:"type"`
	Fatal   bool   `json:"fatal"`
	Message string `json:"message"`
}

func (h *TerminalHandler) terminal(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}

	// 先升级 WebSocket，再建 SSH 会话：握手/认证失败时可以把真实原因经 WS 下发，
	// 前端据此区分「确定性失败」与「瞬时断线」，避免对认证失败反复自动重连闪烁。
	ws, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()

	session, err := h.mgr.NewSession(cfg)
	if err != nil {
		_ = writeWSError(ws, err)
		return
	}
	defer session.Close()

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", 40, 120, modes); err != nil {
		_ = writeWSError(ws, err)
		return
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		_ = writeWSError(ws, err)
		return
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = writeWSError(ws, err)
		return
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		_ = writeWSError(ws, err)
		return
	}
	if err := session.Shell(); err != nil {
		_ = writeWSError(ws, err)
		return
	}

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

// writeWSError 把建连/会话失败原因以错误帧下发后关闭连接。
func writeWSError(ws *websocket.Conn, err error) error {
	frame, _ := json.Marshal(errorFrame{
		Type:    "error",
		Fatal:   isFatalSSH(err),
		Message: err.Error(),
	})
	return ws.WriteMessage(websocket.TextMessage, frame)
}

// isFatalSSH 判定是否为确定性失败：认证被拒、协议/密钥交换握手失败不会靠重试恢复；
// 拨号超时、连接被拒等网络瞬时问题仍允许前端自动重连。
func isFatalSSH(err error) bool {
	msg := err.Error()
	for _, kw := range []string{"unable to authenticate", "handshake failed", "no methods succeeded"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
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
