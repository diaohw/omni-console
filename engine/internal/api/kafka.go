package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"omni-console/engine/internal/conn"
	kafkax "omni-console/engine/internal/kafka"
)

// KafkaHandler Kafka 操作 HTTP API。
type KafkaHandler struct {
	mgr   *kafkax.Manager
	conns *conn.Service
}

// NewKafkaHandler 构造 Kafka Handler。
func NewKafkaHandler(mgr *kafkax.Manager, conns *conn.Service) *KafkaHandler {
	return &KafkaHandler{mgr: mgr, conns: conns}
}

// Register 注册 Kafka 路由。
func (h *KafkaHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/kafka/{id}/topics", h.topics)
	mux.HandleFunc("GET /api/kafka/{id}/groups", h.groups)
	mux.HandleFunc("GET /api/kafka/{id}/messages", h.messages)
	mux.HandleFunc("GET /api/kafka/{id}/partitions", h.partitions)
	mux.HandleFunc("POST /api/kafka/{id}/produce", h.produce)
	mux.HandleFunc("GET /api/kafka/{id}/grouplags", h.grouplags)
}

func (h *KafkaHandler) topics(w http.ResponseWriter, r *http.Request) {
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

func (h *KafkaHandler) groups(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Groups(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) messages(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	topic := r.URL.Query().Get("topic")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	list, err := h.mgr.Messages(r.Context(), cfg, topic, offset, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) partitions(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.TopicPartitions(r.Context(), cfg, r.URL.Query().Get("topic"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type produceReq struct {
	Topic string `json:"topic"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (h *KafkaHandler) produce(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req produceReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Produce(r.Context(), cfg, req.Topic, req.Key, req.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) grouplags(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.GroupLags(r.Context(), cfg, r.URL.Query().Get("group"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
