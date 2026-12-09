package api

import (
	"encoding/json"
	"net/http"

	"omni-console/engine/internal/auth"
)

// AuthHandler 鉴权与用户管理 HTTP API。
type AuthHandler struct {
	auth *auth.Service
}

// NewAuthHandler 构造鉴权 Handler。
func NewAuthHandler(a *auth.Service) *AuthHandler {
	return &AuthHandler{auth: a}
}

// Register 注册鉴权路由。
func (h *AuthHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("GET /api/auth/users", h.users)
	mux.HandleFunc("POST /api/auth/users", h.createUser)
	mux.HandleFunc("DELETE /api/auth/users/{username}", h.deleteUser)
	mux.HandleFunc("GET /api/auth/audits", h.audits)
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
	token, err := h.auth.Login(req.Username, req.Password)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

func (h *AuthHandler) users(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.auth.ListUsers())
}

type createUserReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (h *AuthHandler) createUser(w http.ResponseWriter, r *http.Request) {
	var req createUserReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.auth.CreateUser(req.Username, req.Password, req.Role); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *AuthHandler) deleteUser(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.DeleteUser(r.PathValue("username")); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *AuthHandler) audits(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.auth.ListAudits())
}
