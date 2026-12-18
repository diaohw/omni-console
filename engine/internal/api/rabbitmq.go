package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"omni-console/engine/internal/conn"
	mqx "omni-console/engine/internal/rabbitmq"
)

// errInvalid 构造参数校验错误。
func errInvalid(msg string) error { return errors.New(msg) }

// RabbitMQHandler RabbitMQ 操作 HTTP API，功能对齐 RabbitMQ 管理端（15672）。
type RabbitMQHandler struct {
	mgr   *mqx.Manager
	conns *conn.Service
}

// NewRabbitMQHandler 构造 RabbitMQ Handler。
func NewRabbitMQHandler(mgr *mqx.Manager, conns *conn.Service) *RabbitMQHandler {
	return &RabbitMQHandler{mgr: mgr, conns: conns}
}

// Register 注册 RabbitMQ 路由。
func (h *RabbitMQHandler) Register(mux *http.ServeMux) {
	// 概览 / 拓扑列表
	mux.HandleFunc("GET /api/rabbitmq/{id}/overview", h.overview)
	mux.HandleFunc("GET /api/rabbitmq/{id}/connections", h.connections)
	mux.HandleFunc("GET /api/rabbitmq/{id}/channels", h.channels)
	mux.HandleFunc("GET /api/rabbitmq/{id}/vhosts", h.vhosts)
	mux.HandleFunc("GET /api/rabbitmq/{id}/exchanges", h.exchanges)
	mux.HandleFunc("GET /api/rabbitmq/{id}/queues", h.queues)
	mux.HandleFunc("GET /api/rabbitmq/{id}/bindings", h.bindings)

	// 交换机
	mux.HandleFunc("POST /api/rabbitmq/{id}/exchanges", h.createExchange)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/exchanges", h.deleteExchange)

	// 队列
	mux.HandleFunc("POST /api/rabbitmq/{id}/queues", h.createQueue)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/queues", h.deleteQueue)
	mux.HandleFunc("POST /api/rabbitmq/{id}/queues/purge", h.purgeQueue)

	// 绑定
	mux.HandleFunc("POST /api/rabbitmq/{id}/bindings", h.createBinding)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/bindings", h.deleteBinding)

	// 连接 / 通道关闭
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/connections/{name}", h.closeConnection)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/channels/{name}", h.closeChannel)

	// 消息浏览 / 发布
	mux.HandleFunc("POST /api/rabbitmq/{id}/messages", h.messages)
	mux.HandleFunc("POST /api/rabbitmq/{id}/publish", h.publish)
	mux.HandleFunc("POST /api/rabbitmq/{id}/publish/batch", h.startBatch)
	mux.HandleFunc("GET /api/rabbitmq/{id}/publish/batch/{job}", h.batchStatus)
	mux.HandleFunc("GET /api/rabbitmq/{id}/publish/batch/{job}/stream", h.batchStream)
	mux.HandleFunc("POST /api/rabbitmq/{id}/publish/batch/{job}/cancel", h.cancelBatch)

	// administrator：用户 / 权限 / 策略 / 参数 / 定义
	mux.HandleFunc("GET /api/rabbitmq/{id}/users", h.users)
	mux.HandleFunc("GET /api/rabbitmq/{id}/permissions", h.permissions)
	mux.HandleFunc("GET /api/rabbitmq/{id}/policies", h.policies)
	mux.HandleFunc("GET /api/rabbitmq/{id}/parameters", h.parameters)
	mux.HandleFunc("GET /api/rabbitmq/{id}/global-parameters", h.globalParameters)
	mux.HandleFunc("GET /api/rabbitmq/{id}/definitions", h.exportDefinitions)

	mux.HandleFunc("POST /api/rabbitmq/{id}/vhosts", h.upsertVhost)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/vhosts", h.deleteVhost)
	mux.HandleFunc("POST /api/rabbitmq/{id}/users", h.upsertUser)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/users", h.deleteUser)
	mux.HandleFunc("POST /api/rabbitmq/{id}/permissions", h.grantPermission)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/permissions", h.revokePermission)
	mux.HandleFunc("POST /api/rabbitmq/{id}/policies", h.upsertPolicy)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/policies", h.deletePolicy)
	mux.HandleFunc("POST /api/rabbitmq/{id}/parameters", h.upsertParameter)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/parameters", h.deleteParameter)
	mux.HandleFunc("POST /api/rabbitmq/{id}/global-parameters", h.upsertGlobalParameter)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/global-parameters", h.deleteGlobalParameter)
	mux.HandleFunc("POST /api/rabbitmq/{id}/definitions", h.importDefinitions)

	// 次级管理对象：主题权限 / 运维策略 / 用户限额
	mux.HandleFunc("GET /api/rabbitmq/{id}/topic-permissions", h.topicPermissions)
	mux.HandleFunc("POST /api/rabbitmq/{id}/topic-permissions", h.upsertTopicPermission)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/topic-permissions", h.deleteTopicPermission)
	mux.HandleFunc("GET /api/rabbitmq/{id}/operator-policies", h.operatorPolicies)
	mux.HandleFunc("POST /api/rabbitmq/{id}/operator-policies", h.upsertOperatorPolicy)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/operator-policies", h.deleteOperatorPolicy)
	mux.HandleFunc("GET /api/rabbitmq/{id}/user-limits", h.userLimits)
	mux.HandleFunc("POST /api/rabbitmq/{id}/user-limits", h.upsertUserLimit)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/user-limits", h.deleteUserLimit)
	mux.HandleFunc("GET /api/rabbitmq/{id}/vhost-limits", h.vhostLimits)
	mux.HandleFunc("POST /api/rabbitmq/{id}/vhost-limits", h.upsertVhostLimit)
	mux.HandleFunc("DELETE /api/rabbitmq/{id}/vhost-limits", h.deleteVhostLimit)
}

func (h *RabbitMQHandler) load(w http.ResponseWriter, r *http.Request) (*conn.ConnConfig, bool) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return nil, false
	}
	return cfg, true
}

func (h *RabbitMQHandler) overview(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	result, err := h.mgr.Overview(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *RabbitMQHandler) connections(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Connections(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) channels(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Channels(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) vhosts(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Vhosts(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) exchanges(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Exchanges(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) queues(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Queues(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RabbitMQHandler) bindings(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Bindings(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// ---------- 交换机 ----------

type createExchangeReq struct {
	Vhost      string         `json:"vhost"`
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Durable    bool           `json:"durable"`
	AutoDelete bool           `json:"autoDelete"`
	Internal   bool           `json:"internal"`
	Arguments  map[string]any `json:"arguments"`
}

func (h *RabbitMQHandler) createExchange(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req createExchangeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" || req.Type == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("交换机名与类型必填"))
		return
	}
	if err := h.mgr.CreateExchange(r.Context(), cfg, req.Vhost, req.Name, req.Type, req.Durable, req.AutoDelete, req.Internal, req.Arguments); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteExchange(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	vhost := r.URL.Query().Get("vhost")
	name := r.URL.Query().Get("name")
	ifUnused := r.URL.Query().Get("ifUnused") == "true"
	if name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("交换机名必填"))
		return
	}
	if err := h.mgr.DeleteExchange(r.Context(), cfg, vhost, name, ifUnused); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 队列 ----------

type createQueueReq struct {
	Vhost      string         `json:"vhost"`
	Name       string         `json:"name"`
	Durable    bool           `json:"durable"`
	AutoDelete bool           `json:"autoDelete"`
	Exclusive  bool           `json:"exclusive"`
	Arguments  map[string]any `json:"arguments"`
}

func (h *RabbitMQHandler) createQueue(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req createQueueReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("队列名必填"))
		return
	}
	if err := h.mgr.CreateQueue(r.Context(), cfg, req.Vhost, req.Name, req.Durable, req.AutoDelete, req.Exclusive, req.Arguments); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteQueue(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	vhost := r.URL.Query().Get("vhost")
	name := r.URL.Query().Get("name")
	ifEmpty := r.URL.Query().Get("ifEmpty") == "true"
	ifUnused := r.URL.Query().Get("ifUnused") == "true"
	if name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("队列名必填"))
		return
	}
	if err := h.mgr.DeleteQueue(r.Context(), cfg, vhost, name, ifEmpty, ifUnused); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) purgeQueue(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	vhost := r.URL.Query().Get("vhost")
	name := r.URL.Query().Get("name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("队列名必填"))
		return
	}
	if err := h.mgr.PurgeQueue(r.Context(), cfg, vhost, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 绑定 ----------

type createBindingReq struct {
	Vhost        string         `json:"vhost"`
	Source       string         `json:"source"`
	DestType     string         `json:"destType"` // q 队列 / e 交换机
	Destination  string         `json:"destination"`
	RoutingKey   string         `json:"routingKey"`
	Arguments    map[string]any `json:"arguments"`
}

func (h *RabbitMQHandler) createBinding(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req createBindingReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.DestType == "" {
		req.DestType = "q"
	}
	if req.Source == "" || req.Destination == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("源交换机与目标必填"))
		return
	}
	if err := h.mgr.CreateBinding(r.Context(), cfg, req.Vhost, req.Source, req.DestType, req.Destination, req.RoutingKey, req.Arguments); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) deleteBinding(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	vhost := r.URL.Query().Get("vhost")
	source := r.URL.Query().Get("source")
	destType := r.URL.Query().Get("destType")
	destination := r.URL.Query().Get("destination")
	props := r.URL.Query().Get("props")
	if destType == "" {
		destType = "q"
	}
	if source == "" || destination == "" || props == "" {
		writeErr(w, http.StatusBadRequest, errInvalid("绑定标识不完整"))
		return
	}
	if err := h.mgr.DeleteBinding(r.Context(), cfg, vhost, source, destType, destination, props); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 连接 / 通道 ----------

func (h *RabbitMQHandler) closeConnection(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if err := h.mgr.CloseConnection(r.Context(), cfg, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RabbitMQHandler) closeChannel(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if err := h.mgr.CloseChannel(r.Context(), cfg, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 消息 ----------

type mqMessagesReq struct {
	Vhost    string `json:"vhost"`
	Queue    string `json:"queue"`
	Ackmode  string `json:"ackmode"`
	Count    int    `json:"count"`
}

func (h *RabbitMQHandler) messages(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req mqMessagesReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Count <= 0 {
		req.Count = 10
	}
	list, err := h.mgr.GetMessages(r.Context(), cfg, req.Vhost, req.Queue, req.Ackmode, req.Count)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type mqPublishReq struct {
	Vhost      string         `json:"vhost"`
	Exchange   string         `json:"exchange"`
	RoutingKey string         `json:"routingKey"`
	Payload    string         `json:"payload"`
	Properties map[string]any `json:"properties"`
}

func (h *RabbitMQHandler) publish(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req mqPublishReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Publish(r.Context(), cfg, req.Vhost, req.Exchange, req.RoutingKey, req.Payload, req.Properties); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// 批量投递：投递任务后立刻返回 jobId，进度靠 GET 轮询，避免长时间占用单次请求。
func (h *RabbitMQHandler) startBatch(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.load(w, r)
	if !ok {
		return
	}
	var req mqx.BatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	job, err := h.mgr.StartBatch(cfg, req)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *RabbitMQHandler) batchStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.load(w, r); !ok {
		return
	}
	job, err := h.mgr.BatchOf(r.PathValue("job"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *RabbitMQHandler) cancelBatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.load(w, r); !ok {
		return
	}
	if err := h.mgr.CancelBatch(r.PathValue("job")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// batchStream 批量任务进度 SSE 推送，替代前端轮询。
func (h *RabbitMQHandler) batchStream(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.load(w, r); !ok {
		return
	}
	serveBatchStream(w, r, h.mgr.WatchBatch, r.PathValue("job"))
}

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

// ---- vhost ----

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

// ---- 用户 ----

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

// ---- 权限 ----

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

// ---- 策略 ----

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
		"pattern":   req.Pattern,
		"definition": req.Definition,
		"priority":  req.Priority,
		"apply-to":  req.ApplyTo,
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

// ---- 运行参数 ----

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

// ---- 定义导出 / 导入 ----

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

// ---- 主题权限 ----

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

// ---- 运维策略 ----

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
		"apply-to":  req.ApplyTo,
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

// ---- 用户限额 ----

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

// ---- vhost 限额 ----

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
