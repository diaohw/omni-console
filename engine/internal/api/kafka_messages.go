package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	kafkax "omni-console/engine/internal/kafka"
)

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
