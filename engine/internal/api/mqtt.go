package api

import (
	"encoding/json"
	"net/http"

	"omni-console/engine/internal/conn"
	mqttx "omni-console/engine/internal/mqtt"
)

// MQTTHandler MQTT(EMQX) 操作 HTTP API。
type MQTTHandler struct {
	mgr   *mqttx.Manager
	conns *conn.Service
}

// NewMQTTHandler 构造 MQTT Handler。
func NewMQTTHandler(mgr *mqttx.Manager, conns *conn.Service) *MQTTHandler {
	return &MQTTHandler{mgr: mgr, conns: conns}
}

// Register 注册 MQTT 路由。
func (h *MQTTHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mqtt/{id}/clients", h.clients)
	mux.HandleFunc("GET /api/mqtt/{id}/subscriptions", h.subscriptions)
	mux.HandleFunc("GET /api/mqtt/{id}/topics", h.topics)
	mux.HandleFunc("POST /api/mqtt/{id}/publish", h.publish)
	mux.HandleFunc("POST /api/mqtt/{id}/publish/batch", h.startBatch)
	mux.HandleFunc("GET /api/mqtt/{id}/publish/batch/{job}", h.batchStatus)
	mux.HandleFunc("GET /api/mqtt/{id}/publish/batch/{job}/stream", h.batchStream)
	mux.HandleFunc("POST /api/mqtt/{id}/publish/batch/{job}/cancel", h.cancelBatch)
}

func (h *MQTTHandler) clients(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Clients(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *MQTTHandler) subscriptions(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Subscriptions(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *MQTTHandler) topics(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Topics(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type mqttPublishReq struct {
	Topic   string `json:"topic"`
	Payload string `json:"payload"`
	QoS     int    `json:"qos"`
	Retain  bool   `json:"retain"`
}

func (h *MQTTHandler) publish(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req mqttPublishReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Publish(r.Context(), cfg, req.Topic, req.Payload, req.QoS, req.Retain); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// 批量投递：投递任务后立刻返回 jobId，进度靠 GET 轮询，避免长时间占用单次请求。
func (h *MQTTHandler) startBatch(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req mqttx.BatchRequest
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

func (h *MQTTHandler) batchStatus(w http.ResponseWriter, r *http.Request) {
	if _, err := h.conns.Get(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	job, err := h.mgr.BatchOf(r.PathValue("job"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *MQTTHandler) cancelBatch(w http.ResponseWriter, r *http.Request) {
	if _, err := h.conns.Get(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err := h.mgr.CancelBatch(r.PathValue("job")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// batchStream 批量任务进度 SSE 推送，替代前端轮询。
func (h *MQTTHandler) batchStream(w http.ResponseWriter, r *http.Request) {
	if _, err := h.conns.Get(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	serveBatchStream(w, r, h.mgr.WatchBatch, r.PathValue("job"))
}
