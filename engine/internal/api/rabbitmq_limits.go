package api

import (
	"encoding/json"
	"net/http"
)

func (h *RabbitMQHandler) topicPermissions(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.TopicPermissions(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type topicPermissionReq struct {
	Vhost    string `json:"vhost"`
	User     string `json:"user"`
	Exchange string `json:"exchange"`
	Write    string `json:"write"`
	Read     string `json:"read"`
}

func (h *RabbitMQHandler) upsertTopicPermission(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req topicPermissionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.User == "" || req.Vhost == "" || req.Exchange == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("用户、vhost 与交换器必填"))
		return
	}
	if err := h.mgr.UpsertTopicPermission(r.Context(), cfg, req.Vhost, req.User, req.Exchange, req.Write, req.Read); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteTopicPermission(w http.ResponseWriter, r *http.Request) {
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
	if err := h.mgr.DeleteTopicPermission(r.Context(), cfg, vhost, user); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) operatorPolicies(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.OperatorPolicies(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type upsertOperatorPolicyReq struct {
	Vhost      string         `json:"vhost"`
	Name       string         `json:"name"`
	Pattern    string         `json:"pattern"`
	ApplyTo    string         `json:"applyTo"`
	Priority   int            `json:"priority"`
	Definition map[string]any `json:"definition"`
}

func (h *RabbitMQHandler) upsertOperatorPolicy(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertOperatorPolicyReq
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
	if err := h.mgr.UpsertOperatorPolicy(r.Context(), cfg, req.Vhost, req.Name, body); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteOperatorPolicy(w http.ResponseWriter, r *http.Request) {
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
	if err := h.mgr.DeleteOperatorPolicy(r.Context(), cfg, vhost, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) userLimits(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.UserLimits(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type upsertUserLimitReq struct {
	User  string `json:"user"`
	Type  string `json:"type"` // max-connections / max-channels
	Value int    `json:"value"`
}

func (h *RabbitMQHandler) upsertUserLimit(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertUserLimitReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.User == "" || req.Type == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("用户与限额类型必填"))
		return
	}
	if req.Type != "max-connections" && req.Type != "max-channels" {
		writeErr(w, http.StatusBadRequest, errInvalid("限额类型仅支持 max-connections / max-channels"))
		return
	}
	if req.Value < 0 {
		req.Value = 0
	}
	if err := h.mgr.UpsertUserLimit(r.Context(), cfg, req.User, req.Type, req.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteUserLimit(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	user := r.URL.Query().Get("user")
	limitType := r.URL.Query().Get("type")
	if user == "" || limitType == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("用户与限额类型必填"))
		return
	}
	if err := h.mgr.DeleteUserLimit(r.Context(), cfg, user, limitType); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) vhostLimits(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.VhostLimits(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type upsertVhostLimitReq struct {
	Vhost string `json:"vhost"`
	Type  string `json:"type"` // max-connections / max-queues
	Value int    `json:"value"`
}

func (h *RabbitMQHandler) upsertVhostLimit(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req upsertVhostLimitReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Vhost == "" || req.Type == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("vhost 与限额类型必填"))
		return
	}
	if req.Type != "max-connections" && req.Type != "max-queues" {
		writeErr(w, http.StatusBadRequest, errInvalid("限额类型仅支持 max-connections / max-queues"))
		return
	}
	if req.Value < 0 {
		req.Value = 0
	}
	if err := h.mgr.UpsertVhostLimit(r.Context(), cfg, req.Vhost, req.Type, req.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteVhostLimit(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	vhost := r.URL.Query().Get("vhost")
	limitType := r.URL.Query().Get("type")
	if vhost == "" || limitType == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("vhost 与限额类型必填"))
		return
	}
	if err := h.mgr.DeleteVhostLimit(r.Context(), cfg, vhost, limitType); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
