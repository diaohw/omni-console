package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"omni-console/engine/internal/conn"
	rmqx "omni-console/engine/internal/rocketmq"
)

// RocketMQHandler RocketMQ 操作 HTTP API。
type RocketMQHandler struct {
	mgr   *rmqx.Manager
	conns *conn.Service
}

// NewRocketMQHandler 构造 RocketMQ Handler。
func NewRocketMQHandler(mgr *rmqx.Manager, conns *conn.Service) *RocketMQHandler {
	return &RocketMQHandler{mgr: mgr, conns: conns}
}

// Register 注册 RocketMQ 路由。
func (h *RocketMQHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rocketmq/{id}/topics", h.topics)
	mux.HandleFunc("GET /api/rocketmq/{id}/topics/{topic}/queues", h.queues)
	mux.HandleFunc("POST /api/rocketmq/{id}/topics/create", h.createTopic)
	mux.HandleFunc("POST /api/rocketmq/{id}/topics/delete", h.deleteTopic)
	mux.HandleFunc("GET /api/rocketmq/{id}/groups", h.groups)
	mux.HandleFunc("GET /api/rocketmq/{id}/groups/{group}/stats", h.groupStats)
	mux.HandleFunc("GET /api/rocketmq/{id}/groups/{group}/members", h.groupMembers)
	mux.HandleFunc("POST /api/rocketmq/{id}/groups/reset", h.resetOffset)
	mux.HandleFunc("POST /api/rocketmq/{id}/messages", h.messages)
	mux.HandleFunc("POST /api/rocketmq/{id}/messages/query", h.queryMessages)
	mux.HandleFunc("POST /api/rocketmq/{id}/messages/dlq", h.dlqMessages)
	mux.HandleFunc("POST /api/rocketmq/{id}/messages/trace", h.messageTrace)
	mux.HandleFunc("POST /api/rocketmq/{id}/publish", h.publish)
	mux.HandleFunc("POST /api/rocketmq/{id}/publish/batch", h.startBatch)
	mux.HandleFunc("GET /api/rocketmq/{id}/publish/batch/{job}", h.batchStatus)
	mux.HandleFunc("GET /api/rocketmq/{id}/publish/batch/{job}/stream", h.batchStream)
	mux.HandleFunc("POST /api/rocketmq/{id}/publish/batch/{job}/cancel", h.cancelBatch)
}

func (h *RocketMQHandler) topics(w http.ResponseWriter, r *http.Request) {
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

func (h *RocketMQHandler) groups(w http.ResponseWriter, r *http.Request) {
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

func (h *RocketMQHandler) groupStats(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	group := r.PathValue("group")
	topic := r.URL.Query().Get("topic")
	if topic == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("topic 不能为空"))
		return
	}
	stats, err := h.mgr.ConsumeStats(r.Context(), cfg, group, topic)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (h *RocketMQHandler) groupMembers(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	group := r.PathValue("group")
	members, err := h.mgr.Members(r.Context(), cfg, group)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, members)
}

type rocketResetReq struct {
	Group   string `json:"group"`
	Topic   string `json:"topic"`
	QueueId int32  `json:"queueId"`
	Offset  int64  `json:"offset"`
}

func (h *RocketMQHandler) resetOffset(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req rocketResetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Group == "" || req.Topic == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("group 与 topic 不能为空"))
		return
	}
	if err := h.mgr.ResetOffset(r.Context(), cfg, req.Group, req.Topic, req.QueueId, req.Offset); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RocketMQHandler) queues(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Queues(r.Context(), cfg, r.PathValue("topic"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type rocketTopicReq struct {
	Topic       string `json:"topic"`
	ReadQueue   int    `json:"readQueue"`
	WriteQueue  int    `json:"writeQueue"`
}

func (h *RocketMQHandler) createTopic(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req rocketTopicReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Topic == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("主题名不能为空"))
		return
	}
	if err := h.mgr.CreateTopic(r.Context(), cfg, req.Topic, req.ReadQueue, req.WriteQueue); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RocketMQHandler) deleteTopic(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req rocketTopicReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Topic == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("主题名不能为空"))
		return
	}
	if err := h.mgr.DeleteTopic(r.Context(), cfg, req.Topic); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type rocketMessagesReq struct {
	Group string `json:"group"`
	Topic string `json:"topic"`
	Count int    `json:"count"`
}

func (h *RocketMQHandler) messages(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req rocketMessagesReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	list, err := h.mgr.Browse(r.Context(), cfg, req.Group, req.Topic, req.Count)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RocketMQHandler) queryMessages(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req rocketQueryReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	queueID := int32(-1)
	if req.QueueId != nil {
		queueID = *req.QueueId
	}
	list, err := h.mgr.QueryMessages(r.Context(), cfg, rmqx.MessageQuery{
		Group:   req.Group,
		Topic:   req.Topic,
		Key:     req.Key,
		MsgId:   req.MsgId,
		Tag:     req.Tag,
		BeginMs: req.BeginMs,
		EndMs:   req.EndMs,
		QueueId: queueID,
		Offset:  req.Offset,
		Limit:   req.Limit,
		Order:   req.Order,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RocketMQHandler) dlqMessages(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Group string `json:"group"`
		Limit int    `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	list, err := h.mgr.QueryDLQMessages(r.Context(), cfg, req.Group, req.Limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RocketMQHandler) messageTrace(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Group string `json:"group"`
		Topic string `json:"topic"`
		MsgId string `json:"msgId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	stages, err := h.mgr.MessageTrace(r.Context(), cfg, req.Group, req.Topic, req.MsgId)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, stages)
}

type rocketQueryReq struct {
	Group   string `json:"group"`
	Topic   string `json:"topic"`
	Key     string `json:"key"`
	MsgId   string `json:"msgId"`
	Tag     string `json:"tag"`
	BeginMs int64  `json:"beginMs"`
	EndMs   int64  `json:"endMs"`
	QueueId *int32 `json:"queueId"`
	Offset  int64  `json:"offset"`
	Limit   int    `json:"limit"`
	Order   string `json:"order"`
}

type rocketPublishReq struct {
	Topic   string `json:"topic"`
	Tag     string `json:"tag"`
	Payload string `json:"payload"`
	Count   int    `json:"count"`
}

func (h *RocketMQHandler) publish(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req rocketPublishReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sent, err := h.mgr.Publish(r.Context(), cfg, req.Topic, req.Tag, req.Payload, req.Count)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sent": sent})
}

// 批量投递：投递任务后立刻返回 jobId，进度由 SSE 推送，避免长时间占用单次请求。
func (h *RocketMQHandler) startBatch(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req rmqx.BatchRequest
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

func (h *RocketMQHandler) batchStatus(w http.ResponseWriter, r *http.Request) {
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

func (h *RocketMQHandler) cancelBatch(w http.ResponseWriter, r *http.Request) {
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
func (h *RocketMQHandler) batchStream(w http.ResponseWriter, r *http.Request) {
	if _, err := h.conns.Get(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	serveBatchStream(w, r, h.mgr.WatchBatch, r.PathValue("job"))
}
