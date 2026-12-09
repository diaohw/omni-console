package api

import (
	"encoding/json"
	"net/http"

	"omni-console/engine/internal/conn"
	mqx "omni-console/engine/internal/rabbitmq"
)

// RabbitMQHandler RabbitMQ 操作 HTTP API。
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
	mux.HandleFunc("GET /api/rabbitmq/{id}/overview", h.overview)
	mux.HandleFunc("GET /api/rabbitmq/{id}/exchanges", h.exchanges)
	mux.HandleFunc("GET /api/rabbitmq/{id}/queues", h.queues)
	mux.HandleFunc("GET /api/rabbitmq/{id}/bindings", h.bindings)
	mux.HandleFunc("POST /api/rabbitmq/{id}/messages", h.messages)
	mux.HandleFunc("POST /api/rabbitmq/{id}/publish", h.publish)
}

func (h *RabbitMQHandler) overview(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	result, err := h.mgr.Overview(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *RabbitMQHandler) exchanges(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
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
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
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
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Bindings(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type mqMessagesReq struct {
	Vhost string `json:"vhost"`
	Queue string `json:"queue"`
	Count int    `json:"count"`
}

func (h *RabbitMQHandler) messages(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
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
	list, err := h.mgr.GetMessages(r.Context(), cfg, req.Vhost, req.Queue, req.Count)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type mqPublishReq struct {
	Vhost      string `json:"vhost"`
	Exchange   string `json:"exchange"`
	RoutingKey string `json:"routingKey"`
	Payload    string `json:"payload"`
}

func (h *RabbitMQHandler) publish(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req mqPublishReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Publish(r.Context(), cfg, req.Vhost, req.Exchange, req.RoutingKey, req.Payload); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
