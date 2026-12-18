package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	kafkax "omni-console/engine/internal/kafka"
)

// kafkaRequestTimeout 单次 Kafka 请求（取元数据、列 topic/group 等）的上限。
// 前端的 axios 超时是 30s，这里必须更早收口，才能返回「为什么超时」而不是一句干巴巴的 timeout。
const kafkaRequestTimeout = 20 * time.Second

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
	mux.HandleFunc("GET /api/kafka/{id}/cluster", h.cluster)
	mux.HandleFunc("GET /api/kafka/{id}/topics", h.topics)
	mux.HandleFunc("POST /api/kafka/{id}/topics", h.createTopic)
	mux.HandleFunc("DELETE /api/kafka/{id}/topics", h.deleteTopic)
	mux.HandleFunc("GET /api/kafka/{id}/groups", h.groups)
	mux.HandleFunc("DELETE /api/kafka/{id}/groups", h.deleteGroup)
	mux.HandleFunc("GET /api/kafka/{id}/groupmembers", h.groupMembers)
	mux.HandleFunc("GET /api/kafka/{id}/messages", h.messages)
	mux.HandleFunc("GET /api/kafka/{id}/messages/stream", h.messagesStream)
	mux.HandleFunc("GET /api/kafka/{id}/messages/search", h.searchMessages)
	mux.HandleFunc("GET /api/kafka/{id}/partitions", h.partitions)
	mux.HandleFunc("POST /api/kafka/{id}/produce", h.produce)
	mux.HandleFunc("GET /api/kafka/{id}/grouplags", h.grouplags)
	mux.HandleFunc("POST /api/kafka/{id}/groups/offsets", h.resetOffsets)
	mux.HandleFunc("POST /api/kafka/{id}/groups/offsets/import", h.importOffsets)
	mux.HandleFunc("POST /api/kafka/{id}/groups/clean", h.cleanGroups)
	mux.HandleFunc("POST /api/kafka/{id}/deleterecords", h.deleteRecords)
	mux.HandleFunc("GET /api/kafka/{id}/topicconfigs", h.topicConfigs)
	mux.HandleFunc("PUT /api/kafka/{id}/topicconfigs", h.alterTopicConfigs)
	mux.HandleFunc("POST /api/kafka/{id}/partitions", h.createPartitions)
	mux.HandleFunc("GET /api/kafka/{id}/topicstats", h.topicStats)
	mux.HandleFunc("POST /api/kafka/{id}/topics/reassign", h.reassign)
	mux.HandleFunc("POST /api/kafka/{id}/topics/elect", h.electLeaders)
	mux.HandleFunc("POST /api/kafka/{id}/topics/batchdelete", h.batchDeleteTopics)
	mux.HandleFunc("GET /api/kafka/{id}/health", h.clusterHealth)
	mux.HandleFunc("GET /api/kafka/{id}/brokerconfigs", h.brokerConfigs)
	mux.HandleFunc("POST /api/kafka/{id}/brokerconfigs", h.alterBrokerConfigs)
	mux.HandleFunc("GET /api/kafka/{id}/logdirs", h.logDirs)
	mux.HandleFunc("GET /api/kafka/{id}/acls", h.acls)
	mux.HandleFunc("POST /api/kafka/{id}/acls", h.createACL)
	mux.HandleFunc("DELETE /api/kafka/{id}/acls", h.deleteACL)
	mux.HandleFunc("POST /api/kafka/{id}/produce/sim", h.startSim)
	mux.HandleFunc("GET /api/kafka/{id}/produce/sim/{job}", h.simStatus)
	mux.HandleFunc("GET /api/kafka/{id}/produce/sim/{job}/stream", h.simStream)
	mux.HandleFunc("POST /api/kafka/{id}/produce/sim/{job}/cancel", h.cancelSim)
	mux.HandleFunc("GET /api/kafka/{id}/subjects", h.subjects)
	mux.HandleFunc("GET /api/kafka/{id}/subject", h.subject)
	mux.HandleFunc("POST /api/kafka/{id}/subjects", h.registerSchema)
	mux.HandleFunc("DELETE /api/kafka/{id}/subjects", h.deleteSubject)
}

// timedCtx 给单次请求套上统一上限，避免监听器不可达时代理层一直挂着。
func timedCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), kafkaRequestTimeout)
}

func (h *KafkaHandler) topics(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.Topics(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// cluster 返回集群概览（cluster id / controller / broker 列表），
// 用于在界面上核对「我填的地址」和「broker 自报的地址」是否一致。
func (h *KafkaHandler) cluster(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	info, err := h.mgr.Cluster(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

type createTopicReq struct {
	Name              string `json:"name"`
	Partitions        int32  `json:"partitions"`
	ReplicationFactor int16  `json:"replicationFactor"`
}

func (h *KafkaHandler) createTopic(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req createTopicReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.CreateTopic(ctx, cfg, req.Name, req.Partitions, req.ReplicationFactor); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) deleteTopic(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	topic := r.URL.Query().Get("topic")
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteTopic(ctx, cfg, topic); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// groupMembers 返回所有消费者组及其在线客户端成员（clientID / clientHost / 订阅主题）。
func (h *KafkaHandler) groupMembers(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.GroupMembers(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) deleteGroup(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	group := r.URL.Query().Get("group")
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteGroup(ctx, cfg, group); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) groups(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.Groups(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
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
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.ParseInt(q.Get("offset"), 10, 64)
	ts, _ := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	mq := kafkax.MessageQuery{
		Topic:     q.Get("topic"),
		Offset:    offset,
		Timestamp: ts,
		Limit:     limit,
		// order=desc：只看最近 limit 条并按时间倒序，before 用来往更早翻页
		Reverse:  q.Get("order") == "desc",
		BeforeMs: before,
	}
	if raw := q.Get("partition"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("分区号 %q 不合法", raw))
			return
		}
		pp := int32(p)
		mq.Partition = &pp
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.MessagesQuery(ctx, cfg, mq)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// messagesStream 实时接收（SSE）：从当前末尾开始推送新消息。
//
// 事件：
//   - ready    连接已定位到末尾，附带 topic / partition
//   - messages 一批新消息（Message 数组，与列表接口同结构）
//   - error    连接/消费失败的原因，随后关闭；浏览器 EventSource 会自行重连
//
// 客户端断开（关标签、切页）时 r.Context() 取消，StreamMessages 随之退出，
// 后端不会留下空转的 consumer。
func (h *KafkaHandler) messagesStream(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	q := r.URL.Query()
	topic := strings.TrimSpace(q.Get("topic"))
	if topic == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("topic 不能为空"))
		return
	}
	var partition *int32
	if raw := q.Get("partition"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("分区号 %q 不合法", raw))
			return
		}
		pp := int32(p)
		partition = &pp
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("当前服务不支持流式响应"))
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	// 反向代理（nginx）默认会缓冲响应，实时流必须显式关掉
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ready, _ := json.Marshal(map[string]any{"topic": topic, "partition": partition})
	_, _ = fmt.Fprintf(w, "event: ready\ndata: %s\n\n", ready)
	flusher.Flush()

	const heartbeat = 15 * time.Second
	lastBeat := time.Now()
	ctx := r.Context()
	err = h.mgr.StreamMessages(ctx, cfg, topic, partition, func(batch []kafkax.Message) error {
		if len(batch) > 0 {
			data, err := json.Marshal(batch)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "event: messages\ndata: %s\n\n", data); err != nil {
				return err
			}
			flusher.Flush()
			lastBeat = time.Now()
			return nil
		}
		// 空批次：HTTP/1.1 空闲连接会被中间设备掐断，定期发注释行保活
		if time.Since(lastBeat) >= heartbeat {
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return err
			}
			flusher.Flush()
			lastBeat = time.Now()
		}
		return nil
	})
	if err != nil && ctx.Err() == nil {
		payload, _ := json.Marshal(map[string]string{"message": err.Error()})
		_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", payload)
		flusher.Flush()
	}
}

// searchMessages 服务端扫描匹配 key / value / header，返回命中结果与已扫描条数。
func (h *KafkaHandler) searchMessages(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	maxScan, _ := strconv.Atoi(q.Get("maxScan"))
	ctx, cancel := timedCtx(r)
	defer cancel()
	res, err := h.mgr.SearchMessages(ctx, cfg, q.Get("topic"), q.Get("q"), q.Get("field"), limit, maxScan)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *KafkaHandler) partitions(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.TopicPartitions(ctx, cfg, r.URL.Query().Get("topic"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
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
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.Produce(ctx, cfg, req.Topic, req.Key, req.Value); err != nil {
		writeKafkaErr(w, cfg, err)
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
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.GroupLags(ctx, cfg, r.URL.Query().Get("group"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// resetOffsets 重置消费者组位点；dryRun=true 时只返回将要改成的值，不落盘。
func (h *KafkaHandler) resetOffsets(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req kafkax.OffsetResetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.ResetGroupOffsets(ctx, cfg, req)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// importOffsets 按清单提交消费者组位点（位点 CSV 导入 / 迁移场景）。
func (h *KafkaHandler) importOffsets(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Group  string            `json:"group"`
		Rows   []kafkax.OffsetRow `json:"rows"`
		DryRun bool              `json:"dryRun"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.ImportGroupOffsets(ctx, cfg, req.Group, req.Rows, req.DryRun)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// cleanGroups 批量清理空消费者组；dryRun 时只返回候选。
func (h *KafkaHandler) cleanGroups(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	dryRun := r.URL.Query().Get("dryRun") == "1" || r.URL.Query().Get("dryRun") == "true"
	ctx, cancel := timedCtx(r)
	defer cancel()
	groups, err := h.mgr.CleanEmptyGroups(ctx, cfg, dryRun)
	if err != nil {
		// 部分失败时也把成功清掉的组带回去，前端能看到实际进度
		writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "dryRun": dryRun})
}

// topicStats 主题消息量估算（只算条数）。
func (h *KafkaHandler) topicStats(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.TopicStats(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// reassign 副本重分配：dryRun 只返回计划，执行时把用户确认过的计划原样传回来。
func (h *KafkaHandler) reassign(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Topic       string                        `json:"topic"`
		Assignments []kafkax.PartitionAssignment  `json:"assignments"`
		DryRun      bool                          `json:"dryRun"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	plan, err := h.mgr.ApplyReassign(ctx, cfg, req.Topic, req.Assignments, req.DryRun)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"assignments": plan, "dryRun": req.DryRun})
}

// electLeaders 触发 leader 选举（首选副本 / 可用副本）。
func (h *KafkaHandler) electLeaders(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Topic      string  `json:"topic"`
		Partitions []int32 `json:"partitions"`
		Preferred  bool    `json:"preferred"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	done, err := h.mgr.ElectLeaders(ctx, cfg, req.Topic, req.Partitions, req.Preferred)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"partitions": done, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"partitions": done})
}

// batchDeleteTopics 批量删除主题，返回成功列表与逐条失败原因。
func (h *KafkaHandler) batchDeleteTopics(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Topics []string `json:"topics"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	ok, failed, err := h.mgr.DeleteTopics(ctx, cfg, req.Topics)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": ok, "failed": failed})
}

type deleteRecordsReq struct {
	Topic  string           `json:"topic"`
	UpTo   map[string]int64 `json:"upTo"` // 分区号(字符串) -> 截断 offset
	ToEnd bool             `json:"toEnd"`
	DryRun bool            `json:"dryRun"`
}

func (h *KafkaHandler) deleteRecords(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req deleteRecordsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	upTo := map[int32]int64{}
	for k, v := range req.UpTo {
		p, err := strconv.Atoi(k)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("分区号 %q 不合法", k))
			return
		}
		upTo[int32(p)] = v
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.DeleteRecords(ctx, cfg, req.Topic, upTo, req.ToEnd, req.DryRun)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) topicConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.TopicConfigs(ctx, cfg, r.URL.Query().Get("topic"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type alterConfigsReq struct {
	Topic   string              `json:"topic"`
	Configs []kafkax.ConfigEntry `json:"configs"`
}

func (h *KafkaHandler) alterTopicConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req alterConfigsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.AlterTopicConfigs(ctx, cfg, req.Topic, req.Configs); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type partitionsReq struct {
	Topic string `json:"topic"`
	Total int32  `json:"total"`
}

func (h *KafkaHandler) createPartitions(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req partitionsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.IncreasePartitions(ctx, cfg, req.Topic, req.Total); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) clusterHealth(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	info, err := h.mgr.ClusterHealthOf(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *KafkaHandler) brokerConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var brokers []int32
	for _, s := range r.URL.Query()["broker"] {
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("broker 编号 %q 不合法", s))
			return
		}
		brokers = append(brokers, int32(n))
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.BrokerConfigs(ctx, cfg, brokers)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type alterBrokerConfigsReq struct {
	Broker  int32                 `json:"broker"`
	Configs []kafkax.ConfigEntry  `json:"configs"`
}

func (h *KafkaHandler) alterBrokerConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req alterBrokerConfigsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.AlterBrokerConfigs(ctx, cfg, req.Broker, req.Configs); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) logDirs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.LogDirs(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) acls(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.ACLs(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) createACL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req kafkax.ACLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.CreateACL(ctx, cfg, req); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) deleteACL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req kafkax.ACLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteACL(ctx, cfg, req); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) subjects(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.SchemaSubjects(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) subject(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	sv, err := h.mgr.SchemaOf(ctx, cfg, r.URL.Query().Get("subject"), r.URL.Query().Get("version"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, sv)
}

type registerSchemaReq struct {
	Subject    string `json:"subject"`
	SchemaType string `json:"schemaType"`
	Schema     string `json:"schema"`
}

func (h *KafkaHandler) registerSchema(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req registerSchemaReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	id, err := h.mgr.RegisterSchema(ctx, cfg, req.Subject, req.SchemaType, req.Schema)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"id": id})
}

func (h *KafkaHandler) deleteSubject(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true"
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteSubject(ctx, cfg, r.URL.Query().Get("subject"), permanent); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// 模拟发送：投递任务后立刻返回 jobId，进度靠 GET 轮询，避免长时间占用单次请求。
func (h *KafkaHandler) startSim(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req kafkax.SimRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	_ = ctx // 任务本身跑在后台上下文里，这里只借请求做参数校验
	job, err := h.mgr.StartSim(cfg, req)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *KafkaHandler) simStatus(w http.ResponseWriter, r *http.Request) {
	if _, err := h.conns.Get(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	job, err := h.mgr.SimOf(r.PathValue("job"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *KafkaHandler) cancelSim(w http.ResponseWriter, r *http.Request) {
	if _, err := h.conns.Get(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err := h.mgr.CancelSim(r.PathValue("job")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// simTerminal 判断模拟发送任务是否已到终态。
func simTerminal(status string) bool {
	switch status {
	case "done", "cancelled", "error":
		return true
	}
	return false
}

// simStream 模拟发送任务进度 SSE 推送，替代前端每秒轮询。
//
// 事件：snapshot 任务快照（SimJob 结构，与快照接口同构）；终态后服务端主动关闭流。
// 客户端断开（关标签、切页）时 r.Context() 取消，订阅随之退出，后端不留空转。
func (h *KafkaHandler) simStream(w http.ResponseWriter, r *http.Request) {
	if _, err := h.conns.Get(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	snap, ch, unsub := h.mgr.WatchSim(r.PathValue("job"))
	if snap == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("kafka: 找不到模拟发送任务 %s", r.PathValue("job")))
		return
	}
	defer unsub()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("当前服务不支持流式响应"))
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	// 反向代理默认会缓冲响应，实时流必须显式关掉
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	writeSnap := func(job *kafkax.SimJob) {
		data, _ := json.Marshal(job)
		_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", data)
		flusher.Flush()
	}
	// 先推一次当前快照，避免等下一次进度 tick 才有画面
	writeSnap(snap)
	if simTerminal(snap.Status) {
		return
	}

	const heartbeat = 15 * time.Second
	lastBeat := time.Now()
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case job, ok := <-ch:
			if !ok {
				return
			}
			writeSnap(job)
			lastBeat = time.Now()
			if simTerminal(job.Status) {
				return
			}
		case <-tick.C:
			// 空闲连接会被中间设备掐断，定期发注释行保活
			if time.Since(lastBeat) >= heartbeat {
				_, _ = fmt.Fprint(w, ": keepalive\n\n")
				flusher.Flush()
				lastBeat = time.Now()
			}
		}
	}
}

// writeKafkaErr 把 Kafka 侧错误映射成合适的 HTTP 状态码：// broker 不可达（超时 / 连接被拒 / DNS 失败 / SASL 被拒）返回 502/504，
// 其余才是本服务的 500。具体原因由 kafka.Explain 负责翻译成可操作提示。
func writeKafkaErr(w http.ResponseWriter, _ *conn.ConnConfig, err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		writeErr(w, http.StatusGatewayTimeout, fmt.Errorf(
			"kafka: 在 %s 内未取到元数据，已中止本次请求；%v", kafkaRequestTimeout, err,
		))
		return
	}
	if timeout, ok := kafkax.IsUnreachable(err); ok {
		status := http.StatusBadGateway
		if timeout {
			status = http.StatusGatewayTimeout
		}
		writeErr(w, status, err)
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}