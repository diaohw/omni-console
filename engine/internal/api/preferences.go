package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"omni-console/engine/internal/auth"
	"omni-console/engine/internal/store"
)

var (
	errUnauthorized = errors.New("未登录")
	errTooManyPrefs = errors.New("偏好条目过多（上限 200 条）")
)

// PreferencesHandler 用户偏好读写（独立表 user_pref，按账号隔离）。
//
// 设计要点：
//   - 单机自托管 / 桌面端（不鉴权）统一落到固定主体 "local"，与审计日志口径一致；
//   - cluster 模式按登录用户落库，换账号不会再看到上一个人的主题与网格设置；
//   - 只存「偏好」，不存当前库、打开的标签这类会话上下文（那是本机状态）。
type PreferencesHandler struct {
	store        *store.Swappable
	auth         *auth.Service
	requireLogin bool
}

// NewPreferencesHandler 创建偏好处理器。
func NewPreferencesHandler(st *store.Swappable, a *auth.Service, requireLogin bool) *PreferencesHandler {
	return &PreferencesHandler{store: st, auth: a, requireLogin: requireLogin}
}

// Register 注册偏好相关路由。
func (h *PreferencesHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/preferences", h.get)
	mux.HandleFunc("PUT /api/preferences", h.put)
	mux.HandleFunc("DELETE /api/preferences", h.clear)
}

// PrefsDTO 偏好整包：values 是 key → JSON 文本。
type PrefsDTO struct {
	UserID string            `json:"userId"`
	Values map[string]string `json:"values"`
}

// actor 解析当前请求的偏好主体。
func (h *PreferencesHandler) actor(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !h.requireLogin {
		return "local", true
	}
	u, ok := h.auth.CurrentUser(bearerToken(r))
	if !ok {
		writeErr(w, http.StatusUnauthorized, errUnauthorized)
		return "", false
	}
	return u.Username, true
}

func (h *PreferencesHandler) get(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.actor(w, r)
	if !ok {
		return
	}
	values, err := h.store.ListPrefs(userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if values == nil {
		values = map[string]string{}
	}
	writeJSON(w, http.StatusOK, PrefsDTO{UserID: userID, Values: values})
}

func (h *PreferencesHandler) put(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.actor(w, r)
	if !ok {
		return
	}
	var in struct {
		Values map[string]string `json:"values"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(in.Values) > 200 {
		writeErr(w, http.StatusBadRequest, errTooManyPrefs)
		return
	}
	if err := h.store.SavePrefs(userID, in.Values); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	values, err := h.store.ListPrefs(userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if values == nil {
		values = map[string]string{}
	}
	writeJSON(w, http.StatusOK, PrefsDTO{UserID: userID, Values: values})
}

func (h *PreferencesHandler) clear(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.actor(w, r)
	if !ok {
		return
	}
	if err := h.store.DeletePrefs(userID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, PrefsDTO{UserID: userID, Values: map[string]string{}})
}
