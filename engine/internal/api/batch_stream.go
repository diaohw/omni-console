package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"omni-console/engine/internal/batchjob"
)

// batchTerminal 判断任务是否已到终态。
func batchTerminal(status string) bool {
	switch status {
	case "done", "cancelled", "error":
		return true
	}
	return false
}

// serveBatchStream 以 SSE 推送批量投递任务进度，替代前端每秒轮询。
//
// watch 由各能力域 Manager 提供：返回当前快照、后续快照通道与取消订阅函数。
// 事件：
//   - snapshot 任务快照（BatchJob 结构，与快照接口同构）
//   - 终态（done/cancelled/error）后服务端主动关闭流
//
// 客户端断开（关标签、切页）时 r.Context() 取消，订阅随之退出，后端不留空转。
func serveBatchStream(
	w http.ResponseWriter,
	r *http.Request,
	watch func(jobID string) (*batchjob.Job, <-chan *batchjob.Job, func()),
	jobID string,
) {
	snap, ch, unsub := watch(jobID)
	if snap == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("找不到批量投递任务 %s", jobID))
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

	writeSnap := func(job *batchjob.Job) {
		data, _ := json.Marshal(job)
		_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", data)
		flusher.Flush()
	}

	// 先推一次当前快照，避免等下一次进度 tick 才有画面
	writeSnap(snap)
	if batchTerminal(snap.Status) {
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
			if batchTerminal(job.Status) {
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
