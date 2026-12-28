package api

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"

	"omni-console/engine/internal/auth"
)

// AuthHandler 鉴权与用户管理 HTTP API。
type AuthHandler struct {
	auth *auth.Service
	// authRequired=true（cluster 集群模式）时所有用户管理接口都要求管理员 token；
	// false（standalone 单机模式，含桌面端）时没有登录态，按本机管理员放行，保持单机可用。
	authRequired bool
}

// NewAuthHandler 构造鉴权 Handler。
func NewAuthHandler(a *auth.Service, authRequired bool) *AuthHandler {
	return &AuthHandler{auth: a, authRequired: authRequired}
}

// Register 注册鉴权路由。
func (h *AuthHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("POST /api/auth/logout", h.logout)
	// 无需登录的公开信息：前端据此决定要不要拦到登录页
	mux.HandleFunc("GET /api/auth/mode", h.mode)
	mux.HandleFunc("GET /api/auth/me", h.me)
	mux.HandleFunc("POST /api/auth/password", h.changeOwnPassword)
	mux.HandleFunc("GET /api/auth/users", h.users)
	mux.HandleFunc("POST /api/auth/users", h.createUser)
	mux.HandleFunc("PUT /api/auth/users/{username}", h.updateUser)
	mux.HandleFunc("POST /api/auth/users/{username}/password", h.resetPassword)
	mux.HandleFunc("DELETE /api/auth/users/{username}", h.deleteUser)
	mux.HandleFunc("GET /api/auth/audits", h.audits)
}

// BearerToken 从 Authorization 头取会话 token。
//
// ?token= 只在「浏览器端确实带不了请求头」的三类场景才接受：
//   - WebSocket 升级（xterm 终端、LSP）
//   - EventSource / SSE（批量任务进度、Kafka 消息流）
//   - <a href> 下载直链（SSH/SFTP 文件下载）
//
// 其它接口一律只认 Authorization 头：把 token 放进 URL 会被访问日志、
// Referer、浏览器历史记录下来，泄漏面比省下的几行拼接代码大得多。
func BearerToken(r *http.Request) string {
	if v := r.Header.Get("Authorization"); len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
		return strings.TrimSpace(v[7:])
	}
	if queryTokenAllowed(r) {
		return r.URL.Query().Get("token")
	}
	return ""
}

// queryTokenAllowed 判定当前请求是否属于可接受 ?token= 的无头场景。
func queryTokenAllowed(r *http.Request) bool {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return true
	}
	if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
		return true
	}
	// 下载直链：浏览器直接导航到该 URL，无法附自定义头
	return strings.HasPrefix(r.URL.Path, "/api/ssh/") && strings.HasSuffix(r.URL.Path, "/download")
}

// actor 解析当前操作者：
//   - 有合法 token → 对应账号
//   - 未启用鉴权（单机）→ 视作本机管理员
//   - 启用鉴权但没带 token → 401
func (h *AuthHandler) actor(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	if u, ok := h.auth.CurrentUser(BearerToken(r)); ok {
		return u, true
	}
	if !h.authRequired {
		return &auth.User{Username: "local", Role: "admin"}, true
	}
	writeErr(w, http.StatusUnauthorized, errors.New("未登录"))
	return nil, false
}

// requireAdmin 在 actor 基础上要求 admin 角色。
func (h *AuthHandler) requireAdmin(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	u, ok := h.actor(w, r)
	if !ok {
		return nil, false
	}
	if u.Role != "admin" {
		writeErr(w, http.StatusForbidden, errors.New("需要管理员权限"))
		return nil, false
	}
	return u, true
}

// requireClusterAdmin 账号管理只在集群模式（启用登录鉴权）下提供。
// 单机/桌面模式没有登录入口，创建出来的账号永远用不上，直接拒绝以免留下幽灵数据。
func (h *AuthHandler) requireClusterAdmin(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	if !h.authRequired {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "单机模式不使用账号体系，账号管理仅在集群模式可用",
			"code":  "AUTH_DISABLED",
		})
		return nil, false
	}
	return h.requireAdmin(w, r)
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *AuthHandler) login(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// 客户端地址参与限速键：同一账号从不同来源爆破时各自计数
	clientKey := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		clientKey = host
	}
	token, user, err := h.auth.LoginWithClient(strings.TrimSpace(req.Username), req.Password, clientKey)
	if err != nil {
		var limited *auth.ErrTooManyAttempts
		if errors.As(err, &limited) {
			secs := int(limited.RetryAfter.Seconds())
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":      err.Error(),
				"code":       "TOO_MANY_ATTEMPTS",
				"retryAfter": secs,
			})
			return
		}
		writeErr(w, http.StatusUnauthorized, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":    token,
		"username": user.Username,
		"role":     user.Role,
	})
}

func (h *AuthHandler) logout(w http.ResponseWriter, r *http.Request) {
	if t := BearerToken(r); t != "" {
		h.auth.Logout(t)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// mode 公开部署信息：authRequired 表示这个实例是否强制登录。
func (h *AuthHandler) mode(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"authRequired": h.authRequired})
}

// me 返回当前登录用户；未启用鉴权的单机模式返回本机管理员。
func (h *AuthHandler) me(w http.ResponseWriter, r *http.Request) {
	u, ok := h.actor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (h *AuthHandler) users(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireClusterAdmin(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, h.auth.ListUsers())
}

type createUserReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (h *AuthHandler) createUser(w http.ResponseWriter, r *http.Request) {
	op, ok := h.requireClusterAdmin(w, r)
	if !ok {
		return
	}
	var req createUserReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.auth.CreateUser(req.Username, req.Password, req.Role); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	h.auth.Audit(op.Username, "user_create", req.Username+" role="+req.Role)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type updateUserReq struct {
	Role string `json:"role"`
}

func (h *AuthHandler) updateUser(w http.ResponseWriter, r *http.Request) {
	op, ok := h.requireClusterAdmin(w, r)
	if !ok {
		return
	}
	var req updateUserReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := r.PathValue("username")
	if err := h.auth.SetRole(name, req.Role, op.Username); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	h.auth.Audit(op.Username, "user_role", name+" -> "+req.Role)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type resetPasswordReq struct {
	Password string `json:"password"`
}

// resetPassword 管理员重置他人密码。
func (h *AuthHandler) resetPassword(w http.ResponseWriter, r *http.Request) {
	op, ok := h.requireClusterAdmin(w, r)
	if !ok {
		return
	}
	var req resetPasswordReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := r.PathValue("username")
	if err := h.auth.SetPassword(name, req.Password, op.Username); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	h.auth.Audit(op.Username, "user_password_reset", name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type changePasswordReq struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

// changeOwnPassword 任何登录用户都能改自己的密码。
func (h *AuthHandler) changeOwnPassword(w http.ResponseWriter, r *http.Request) {
	u, ok := h.actor(w, r)
	if !ok {
		return
	}
	var req changePasswordReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.auth.ChangePassword(u.Username, req.OldPassword, req.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	h.auth.Audit(u.Username, "user_password_change", u.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *AuthHandler) deleteUser(w http.ResponseWriter, r *http.Request) {
	op, ok := h.requireClusterAdmin(w, r)
	if !ok {
		return
	}
	name := r.PathValue("username")
	if err := h.auth.DeleteUser(name, op.Username); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	h.auth.Audit(op.Username, "user_delete", name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *AuthHandler) audits(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireClusterAdmin(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, h.auth.ListAudits())
}
