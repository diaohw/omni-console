// Package batchjob 提供通用的异步批量投递任务模型。
//
// 各 MQ（RabbitMQ / RocketMQ / MQTT / Kafka）发布结构不同，但批量投递的
// 进度跟踪、取消、占位符展开、任务快照是同一套逻辑：后台 goroutine 逐条投递，
// 前端按 jobID 轮询进度，避免长请求把 HTTP 超时打穿。
//
// Publisher 由各能力域提供：把第 seq 条消息投到 target，返回投递错误。
package batchjob

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"omni-console/engine/internal/conn"
)

// 单次任务上限：每目标条数、总条数。灌数据是破坏性操作，宁可拒绝也不放开。
const (
	MaxPerTarget  = 5000
	MaxTotal      = 20000
	jobKeepAlive  = 30 * time.Minute
)

// TargetResult 单个投递目标的发送结果。
type TargetResult struct {
	Target string `json:"target"`
	Sent   uint64 `json:"sent"`
	Failed uint64 `json:"failed"`
	Err    string `json:"err,omitempty"`
}

// Publisher 投一条消息到 target。seq 从 1 递增，用于占位符替换。
type Publisher func(ctx context.Context, seq int64, target string) error

// Job 一个批量投递任务的进度快照。
type Job struct {
	ID      string         `json:"id"`
	ConnID  string         `json:"connId"`
	Kind    string         `json:"kind"` // rabbitmq / rocketmq / mqtt / kafka
	Status  string         `json:"status"` // running / done / cancelled / error
	Targets []string       `json:"targets"`
	Count   int            `json:"count"` // 每个目标投递条数
	Total   int            `json:"total"`
	Rate    int            `json:"rate"` // 每秒总条数，0 = 不限速
	Sent    uint64         `json:"sent"`
	Failed  uint64         `json:"failed"`
	ByTarget []TargetResult `json:"byTarget"`
	Err     string         `json:"err,omitempty"`
	StartedAt time.Time    `json:"startedAt"`
	FinishedAt *time.Time   `json:"finishedAt,omitempty"`

	mu       sync.Mutex
	cancel   context.CancelFunc
	watchers map[chan *Job]struct{}
}

// Manager 批量投递任务注册表：运行中 / 已完成任务都保留，供前端轮询进度。
type Manager struct {
	mu   sync.Mutex
	jobs map[string]*Job
}

// NewManager 构造任务注册表。
func NewManager() *Manager {
	return &Manager{jobs: map[string]*Job{}}
}

// StartRequest 启动批量任务的通用参数。
type StartRequest struct {
	Targets []string
	Count   int
	Rate    int
	Pub     Publisher
}

// Start 启动一个批量投递任务，立即返回任务快照（Status=running）。
func (m *Manager) Start(cfg *conn.ConnConfig, kind string, req StartRequest) (*Job, error) {
	targets := normalize(req.Targets)
	if len(targets) == 0 {
		return nil, fmt.Errorf("%s: 至少选择一个投递目标", kind)
	}
	if req.Count <= 0 {
		req.Count = 1
	}
	if req.Count > MaxPerTarget {
		return nil, fmt.Errorf("%s: 每个目标最多 %d 条", kind, MaxPerTarget)
	}
	total := req.Count * len(targets)
	if total > MaxTotal {
		return nil, fmt.Errorf("%s: 本次共 %d 条，超过 %d 条上限", kind, total, MaxTotal)
	}
	if req.Rate < 0 {
		req.Rate = 0
	}

	m.sweep()

	ctx, cancel := context.WithCancel(context.Background())
	job := &Job{
		ID:        fmt.Sprintf("batch-%d", time.Now().UnixNano()),
		ConnID:    cfg.ID,
		Kind:      kind,
		Status:    "running",
		Targets:   targets,
		Count:     req.Count,
		Total:     total,
		Rate:      req.Rate,
		ByTarget:  make([]TargetResult, 0, len(targets)),
		StartedAt: time.Now(),
		cancel:    cancel,
	}
	m.mu.Lock()
	m.jobs[job.ID] = job
	m.mu.Unlock()

	go m.run(ctx, cfg, job, req.Pub)
	return job.Snapshot(), nil
}

// Of 取任务快照（浅拷贝，避免和后台 goroutine 抢字段）。
func (m *Manager) Of(jobID string) (*Job, error) {
	m.mu.Lock()
	job, ok := m.jobs[jobID]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("找不到批量投递任务 %s", jobID)
	}
	return job.Snapshot(), nil
}

// Cancel 取消一个运行中的任务。
func (m *Manager) Cancel(jobID string) error {
	m.mu.Lock()
	job, ok := m.jobs[jobID]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("找不到批量投递任务 %s", jobID)
	}
	job.mu.Lock()
	cancel := job.cancel
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// Watch 订阅任务进度：返回当前快照、后续快照通道与取消订阅函数。
// 通道缓冲 4 条，接收方跟不上时丢弃旧进度，避免阻塞投递 goroutine。
func (m *Manager) Watch(jobID string) (*Job, <-chan *Job, func()) {
	m.mu.Lock()
	job, ok := m.jobs[jobID]
	m.mu.Unlock()
	if !ok {
		return nil, nil, func() {}
	}
	job.mu.Lock()
	snap := job.snapshotLocked()
	// 已结束的任务不会再通知订阅者：直接返回一个已关闭的通道。
	if snap.FinishedAt != nil {
		job.mu.Unlock()
		done := make(chan *Job)
		close(done)
		return snap, done, func() {}
	}
	ch := make(chan *Job, 4)
	if job.watchers == nil {
		job.watchers = map[chan *Job]struct{}{}
	}
	job.watchers[ch] = struct{}{}
	job.mu.Unlock()

	// 通道始终由 finishJob 关闭，unsub 只负责摘除订阅。
	// 这样客户端正常退出、任务恰好同时结束时都不会重复关闭通道。
	unsub := func() {
		job.mu.Lock()
		delete(job.watchers, ch)
		job.mu.Unlock()
	}
	return snap, ch, unsub
}

// run 后台执行：目标之间交替投递，rate 是「总速率」，多目标时每个目标都能看到数据。
func (m *Manager) run(ctx context.Context, cfg *conn.ConnConfig, job *Job, pub Publisher) {
	results := make([]TargetResult, len(job.Targets))
	for i, t := range job.Targets {
		results[i].Target = t
	}
	var sent, failed uint64
	var seq int64

	var interval time.Duration
	if job.Rate > 0 {
		interval = time.Second / time.Duration(job.Rate)
	}

	for round := 0; round < job.Count; round++ {
		for i, target := range job.Targets {
			if ctx.Err() != nil {
				job.progress(results, sent, failed)
				finishJob(job, "cancelled", "")
				return
			}
			n := atomic.AddInt64(&seq, 1)
			if err := pub(ctx, n, target); err != nil {
				failed++
				results[i].Failed++
				if results[i].Err == "" {
					results[i].Err = err.Error()
				}
			} else {
				sent++
				results[i].Sent++
			}
			if interval > 0 || n%200 == 0 {
				// 限量时每条都刷、不限速时每 200 条刷一次，前端进度不至于长时间不动
				job.progress(results, sent, failed)
			}
			if interval > 0 {
				select {
				case <-time.After(interval):
				case <-ctx.Done():
				}
			}
		}
	}
	job.progress(results, sent, failed)
	finishJob(job, "done", "")
}

// progress 写入发送进度（拷贝 results，避免和快照读取共用切片），并通知订阅者。
func (job *Job) progress(results []TargetResult, sent, failed uint64) {
	job.mu.Lock()
	job.ByTarget = append([]TargetResult{}, results...)
	job.Sent = sent
	job.Failed = failed
	job.notifyLocked()
	job.mu.Unlock()
}

// notifyLocked 向所有订阅者推送一份快照。调用方须持有 job.mu。
//
// 通道满时淘汰最旧的一条再写入最新快照：只丢弃旧进度没关系，但终态快照
// 必须排在通道里，否则接收方可能只看到 running 就等不到结束通知。
func (job *Job) notifyLocked() {
	snap := job.snapshotLocked()
	for ch := range job.watchers {
		select {
		case ch <- snap:
		default:
			// 接收方是唯一的读取者，这里只淘汰一条旧进度腾位置。
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
}

// snapshotLocked 返回一份可安全序列化的副本。调用方须持有 job.mu。
func (job *Job) snapshotLocked() *Job {
	// 字段级构造：直接 *job 会连带复制 mu（copylocks），cancel/watchers 也不该带出。
	cp := &Job{
		ID:        job.ID,
		ConnID:    job.ConnID,
		Kind:      job.Kind,
		Status:    job.Status,
		Targets:   append([]string{}, job.Targets...),
		Count:     job.Count,
		Total:     job.Total,
		Rate:      job.Rate,
		Sent:      job.Sent,
		Failed:    job.Failed,
		ByTarget:  append([]TargetResult{}, job.ByTarget...),
		Err:       job.Err,
		StartedAt: job.StartedAt,
	}
	if job.FinishedAt != nil {
		t := *job.FinishedAt
		cp.FinishedAt = &t
	}
	return cp
}

// Snapshot 返回一份可安全序列化的副本。
func (job *Job) Snapshot() *Job {
	job.mu.Lock()
	defer job.mu.Unlock()
	return job.snapshotLocked()
}

func finishJob(job *Job, status, errMsg string) {
	now := time.Now()
	job.mu.Lock()
	job.Status = status
	job.Err = errMsg
	job.FinishedAt = &now
	cancel := job.cancel
	job.cancel = nil
	job.notifyLocked()
	for ch := range job.watchers {
		delete(job.watchers, ch)
		close(ch)
	}
	job.watchers = nil
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// sweep 清理超过保留期的已结束任务，避免注册表无限增长。
func (m *Manager) sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for id, job := range m.jobs {
		// FinishedAt 由任务 goroutine 在 job.mu 下写入，读取必须使用同一把锁。
		job.mu.Lock()
		expired := job.FinishedAt != nil && now.Sub(*job.FinishedAt) > jobKeepAlive
		job.mu.Unlock()
		if expired {
			delete(m.jobs, id)
		}
	}
}

// Expand 展开模板占位符：{{seq}} {{uuid}} {{ts}} {{target}}。
func Expand(tpl string, seq int64, target string) string {
	r := strings.NewReplacer(
		"{{seq}}", fmt.Sprintf("%d", seq),
		"{{uuid}}", randomHex(8),
		"{{ts}}", time.Now().Format("2006-01-02T15:04:05.000Z07:00"),
		"{{target}}", target,
	)
	return r.Replace(tpl)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func normalize(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
