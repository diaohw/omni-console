package api

import (
	"encoding/json"
	"errors"
	"net/http"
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

// bearerToken 从 Authorization 头或 ?token= 取 token（后者给 <a href> 下载兜底）。
func bearerToken(r *http.Request) string {
	if v := r.Header.Get("Authorization"); len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
		return v[7:]
	}
	return r.URL.Query().Get("token")
}

// actor 解析当前操作者：
//   - 有合法 token → 对应账号
//   - 未启用鉴权（单机）→ 视作本机管理员
//   - 启用鉴权但没带 token → 401
func (h *AuthHandler) actor(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	if u, ok := h.auth.CurrentUser(bearerToken(r)); ok {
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
	token, user, err := h.auth.Login(strings.TrimSpace(req.Username), req.Password)
	if err != nil {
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
	if t := bearerToken(r); t != "" {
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
	if _, ok := h.requireAdmin(w, r); !ok {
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
	op, ok := h.requireAdmin(w, r)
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
	op, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	var req updateUserReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := r.PathValue("username")
	if err := h.auth.SetRole(name, req.Role); err != nil {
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
	op, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	var req resetPasswordReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := r.PathValue("username")
	if err := h.auth.SetPassword(name, req.Password); err != nil {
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
	op, ok := h.requireAdmin(w, r)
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
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, h.auth.ListAudits())
}
