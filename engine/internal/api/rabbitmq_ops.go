package api

import (
	"encoding/json"
	"net/http"

	mqx "omni-console/engine/internal/rabbitmq"
)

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

type createBindingReq struct {
	Vhost       string         `json:"vhost"`
	Source      string         `json:"source"`
	DestType    string         `json:"destType"` // q 队列 / e 交换机
	Destination string         `json:"destination"`
	RoutingKey  string         `json:"routingKey"`
	Arguments   map[string]any `json:"arguments"`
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

type mqMessagesReq struct {
	Vhost   string `json:"vhost"`
	Queue   string `json:"queue"`
	Ackmode string `json:"ackmode"`
	Count   int    `json:"count"`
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
