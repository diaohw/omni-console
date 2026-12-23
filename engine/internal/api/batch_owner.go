package api

import (
	"fmt"
	"net/http"

	"omni-console/engine/internal/batchjob"
	kafkax "omni-console/engine/internal/kafka"
)

// batchLookup 按任务 ID 读取批量任务快照。
type batchLookup func(jobID string) (*batchjob.Job, error)

// simLookup 按任务 ID 读取 Kafka 模拟发送任务快照。
type simLookup func(jobID string) (*kafkax.SimJob, error)

// batchNotFound 返回统一的“批量任务不存在”错误。
// 任务缺失与任务属于其他连接必须共用同一文案，避免调用方按错误差异枚举别人的任务 ID。
func batchNotFound(jobID string) error {
	return fmt.Errorf("找不到批量投递任务 %s", jobID)
}

// simNotFound 返回 Kafka 模拟发送任务的“不存在”错误（沿用原有文案）。
func simNotFound(jobID string) error {
	return fmt.Errorf("kafka: 找不到模拟发送任务 %s", jobID)
}

// ownedConnJob 读取任务快照并校验其归属 connID。
// 读取失败、任务不存在、任务归属其他连接（或连接 ID 为空）一律返回 ok=false；
// 只返回不带锁的快照，不持有任何任务或注册表锁。
func ownedConnJob[T any](jobID, connID string, of func(string) (*T, error), owner func(*T) string) (*T, bool) {
	if of == nil || connID == "" {
		return nil, false
	}
	job, err := of(jobID)
	if err != nil || job == nil || owner(job) != connID {
		return nil, false
	}
	return job, true
}

// ownedBatchJob 读取批量投递任务并校验其归属 connID。
func ownedBatchJob(jobID, connID string, of batchLookup) (*batchjob.Job, error) {
	job, ok := ownedConnJob(jobID, connID, of, func(j *batchjob.Job) string { return j.ConnID })
	if !ok {
		return nil, batchNotFound(jobID)
	}
	return job, nil
}

// ownedSimJob 读取 Kafka 模拟发送任务并校验其归属 connID。
func ownedSimJob(jobID, connID string, of simLookup) (*kafkax.SimJob, error) {
	job, ok := ownedConnJob(jobID, connID, of, func(j *kafkax.SimJob) string { return j.ConnID })
	if !ok {
		return nil, simNotFound(jobID)
	}
	return job, nil
}

// writeBatchStatus 校验任务归属后输出快照；不存在或不属于该连接统一 404。
func writeBatchStatus(w http.ResponseWriter, jobID, connID string, of batchLookup) {
	job, err := ownedBatchJob(jobID, connID, of)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// cancelOwnedBatch 先校验任务归属再取消；不属于该连接的任务不会被取消。
func cancelOwnedBatch(w http.ResponseWriter, jobID, connID string, of batchLookup, cancel func(string) error) {
	if _, err := ownedBatchJob(jobID, connID, of); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if cancel == nil {
		writeErr(w, http.StatusNotFound, batchNotFound(jobID))
		return
	}
	if err := cancel(jobID); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// streamOwnedBatch 校验任务归属后才进入 SSE 推送。
// 归属校验发生在 serveBatchStream 写 text/event-stream 响应头之前，
// 跨连接请求只会得到普通 JSON 404，不会拿到其他连接的任务快照或订阅进度。
func streamOwnedBatch(
	w http.ResponseWriter,
	r *http.Request,
	jobID, connID string,
	of batchLookup,
	watch func(jobID string) (*batchjob.Job, <-chan *batchjob.Job, func()),
) {
	if _, err := ownedBatchJob(jobID, connID, of); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	serveBatchStream(w, r, watch, jobID)
}

// writeSimStatus 校验 Kafka 模拟发送任务归属后输出快照；不存在或不属于该连接统一 404。
func writeSimStatus(w http.ResponseWriter, jobID, connID string, of simLookup) {
	job, err := ownedSimJob(jobID, connID, of)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// cancelOwnedSim 先校验 Kafka 模拟发送任务归属再取消；不属于该连接的任务不会被取消。
func cancelOwnedSim(w http.ResponseWriter, jobID, connID string, of simLookup, cancel func(string) error) {
	if _, err := ownedSimJob(jobID, connID, of); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if cancel == nil {
		writeErr(w, http.StatusNotFound, simNotFound(jobID))
		return
	}
	if err := cancel(jobID); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
