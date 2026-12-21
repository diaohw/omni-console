package api

import (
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
