package api

import (
	"encoding/json"
	"net/http"
)

func (h *RabbitMQHandler) users(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Users(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) permissions(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Permissions(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) policies(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Policies(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) parameters(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Parameters(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) globalParameters(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.GlobalParameters(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type upsertVhostReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Tags        string `json:"tags"`
	Tracing     bool   `json:"tracing"`
}

func (h *RabbitMQHandler) upsertVhost(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertVhostReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("vhost 名必填"))
		return
	}
	body := map[string]any{
		"description": req.Description,
		"tags":        req.Tags,
		"tracing":     req.Tracing,
	}
	if err := h.mgr.UpsertVhost(r.Context(), cfg, req.Name, body); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteVhost(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("vhost 名必填"))
		return
	}
	if err := h.mgr.DeleteVhost(r.Context(), cfg, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type upsertUserReq struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Tags     string `json:"tags"`
}

func (h *RabbitMQHandler) upsertUser(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertUserReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("用户名必填"))
		return
	}
	body := map[string]any{"tags": req.Tags}
	if req.Password != "" {
		body["password"] = req.Password
	}
	if err := h.mgr.UpsertUser(r.Context(), cfg, req.Name, body); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteUser(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("用户名必填"))
		return
	}
	if err := h.mgr.DeleteUser(r.Context(), cfg, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type grantPermissionReq struct {
	Vhost     string `json:"vhost"`
	User      string `json:"user"`
	Configure string `json:"configure"`
	Write     string `json:"write"`
	Read      string `json:"read"`
}

func (h *RabbitMQHandler) grantPermission(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req grantPermissionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.User == "" || req.Vhost == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("用户与 vhost 必填"))
		return
	}
	if err := h.mgr.GrantPermission(r.Context(), cfg, req.Vhost, req.User, req.Configure, req.Write, req.Read); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) revokePermission(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	vhost := r.URL.Query().Get("vhost")
	user := r.URL.Query().Get("user")
	if user == "" || vhost == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("用户与 vhost 必填"))
		return
	}
	if err := h.mgr.RevokePermission(r.Context(), cfg, vhost, user); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type upsertPolicyReq struct {
	Vhost      string         `json:"vhost"`
	Name       string         `json:"name"`
	Pattern    string         `json:"pattern"`
	ApplyTo    string         `json:"applyTo"`
	Priority   int            `json:"priority"`
	Definition map[string]any `json:"definition"`
}

func (h *RabbitMQHandler) upsertPolicy(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertPolicyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" || req.Vhost == "" || req.Pattern == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("vhost、策略名与匹配模式必填"))
		return
	}
	if req.ApplyTo == "" {
		req.ApplyTo = "queues"
	}
	if req.Definition == nil {
		req.Definition = map[string]any{}
	}
	body := map[string]any{
		"pattern":    req.Pattern,
		"definition": req.Definition,
		"priority":   req.Priority,
		"apply-to":   req.ApplyTo,
	}
	if err := h.mgr.UpsertPolicy(r.Context(), cfg, req.Vhost, req.Name, body); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deletePolicy(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	vhost := r.URL.Query().Get("vhost")
	name := r.URL.Query().Get("name")
	if name == "" || vhost == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("vhost 与策略名必填"))
		return
	}
	if err := h.mgr.DeletePolicy(r.Context(), cfg, vhost, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type upsertParameterReq struct {
	Component string `json:"component"`
	Vhost     string `json:"vhost"`
	Name      string `json:"name"`
	Value     any    `json:"value"`
}

func (h *RabbitMQHandler) upsertParameter(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertParameterReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Component == "" || req.Vhost == "" || req.Name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("组件、vhost 与参数名必填"))
		return
	}
	if err := h.mgr.UpsertParameter(r.Context(), cfg, req.Component, req.Vhost, req.Name, req.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteParameter(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	component := r.URL.Query().Get("component")
	vhost := r.URL.Query().Get("vhost")
	name := r.URL.Query().Get("name")
	if component == "" || vhost == "" || name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("组件、vhost 与参数名必填"))
		return
	}
	if err := h.mgr.DeleteParameter(r.Context(), cfg, component, vhost, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type upsertGlobalParamReq struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

func (h *RabbitMQHandler) upsertGlobalParameter(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertGlobalParamReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("参数名必填"))
		return
	}
	if err := h.mgr.UpsertGlobalParameter(r.Context(), cfg, req.Name, req.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteGlobalParameter(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("参数名必填"))
		return
	}
	if err := h.mgr.DeleteGlobalParameter(r.Context(), cfg, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) exportDefinitions(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	body, err := h.mgr.ExportDefinitions(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="rabbitmq-definitions.json"`)
	_, _ = w.Write(body)
}

func (h *RabbitMQHandler) importDefinitions(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var body any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.ImportDefinitions(r.Context(), cfg, body); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
