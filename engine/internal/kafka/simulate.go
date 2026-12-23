package kafka

// 模拟消息发送：一次往多个主题灌测试数据，可选关联消费者组看 lag 变化。
// 任务在后台 goroutine 里跑，前端按 jobID 轮询进度，避免长请求把 HTTP 超时打穿。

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

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

// 单次任务上限：主题数、每主题条数、总条数。灌数据是破坏性操作，宁可拒绝也不放开。
const (
	simMaxTopics    = 20
	simMaxPerTopic  = 5000
	simMaxTotal     = 20000
	simJobKeepAlive = 30 * time.Minute
)

// SimRequest 模拟发送请求。
type SimRequest struct {
	Topics        []string          `json:"topics"`
	Groups        []string          `json:"groups"`        // 可选：发送前后对比这些组的 lag
	Count         int               `json:"count"`         // 每个主题发送条数
	Rate          int               `json:"rate"`          // 每秒总条数，0 = 不限速
	KeyTemplate   string            `json:"keyTemplate"`   // 支持 {{seq}} {{uuid}} {{ts}} {{topic}}
	ValueTemplate string            `json:"valueTemplate"` // 同上，为空时写内置 JSON
	Headers       map[string]string `json:"headers"`
	Partition     int32             `json:"partition"` // -1 表示由 key 哈希决定 / 无 key 时轮询
}

// SimTopicResult 单个主题的发送结果。
type SimTopicResult struct {
	Topic  string `json:"topic"`
	Sent   uint64 `json:"sent"`
	Failed uint64 `json:"failed"`
	Err    string `json:"err,omitempty"`
}

// SimGroupLag 某个组在选定主题上的 lag 快照。
type SimGroupLag struct {
	Group string `json:"group"`
	Topic string `json:"topic"`
	Lag   int64  `json:"lag"`
}

// SimJob 一个模拟发送任务的进度快照。
type SimJob struct {
	ID         string           `json:"id"`
	ConnID     string           `json:"connId"`
	Status     string           `json:"status"` // running / done / cancelled / error
	Topics     []string         `json:"topics"`
	Groups     []string         `json:"groups"`
	Count      int              `json:"count"` // 每主题条数
	Total      int              `json:"total"`
	Rate       int              `json:"rate"`
	Sent       uint64           `json:"sent"`
	Failed     uint64           `json:"failed"`
	ByTopic    []SimTopicResult `json:"byTopic"`
	Baseline   []SimGroupLag    `json:"baseline"`
	Final      []SimGroupLag    `json:"final"`
	Err        string           `json:"err,omitempty"`
	StartedAt  time.Time        `json:"startedAt"`
	FinishedAt *time.Time       `json:"finishedAt,omitempty"`

	// mu 保护上面的计数字段：后台 goroutine 写、HTTP 请求读
	mu       sync.Mutex
	cancel   context.CancelFunc
	watchers map[chan *SimJob]struct{}
}

// StartSim 启动一个模拟发送任务，立即返回任务快照（Status=running）。
func (m *Manager) StartSim(cfg *conn.ConnConfig, req SimRequest) (*SimJob, error) {
	topics := []string{}
	seen := map[string]bool{}
	for _, t := range req.Topics {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		topics = append(topics, t)
	}
	if len(topics) == 0 {
		return nil, fmt.Errorf("kafka: 至少选择一个主题")
	}
	if len(topics) > simMaxTopics {
		return nil, fmt.Errorf("kafka: 一次最多选 %d 个主题", simMaxTopics)
	}
	if req.Count <= 0 {
		req.Count = 10
	}
	if req.Count > simMaxPerTopic {
		return nil, fmt.Errorf("kafka: 每个主题最多 %d 条", simMaxPerTopic)
	}
	total := req.Count * len(topics)
	if total > simMaxTotal {
		return nil, fmt.Errorf("kafka: 本次共 %d 条，超过 %d 条上限", total, simMaxTotal)
	}
	if req.Rate < 0 {
		req.Rate = 0
	}

	m.sweepSims()

	// 主题必须存在：先校验一遍，避免任务跑起来才一个个报 UNKNOWN_TOPIC
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	listed, err := listTopicsOf(client)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	missing := []string{}
	for _, t := range topics {
		if listed[t] == 0 {
			missing = append(missing, t)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("kafka: 主题不存在：%s", strings.Join(missing, ", "))
	}

	ctx, cancel := context.WithCancel(context.Background())
	job := &SimJob{
		ID:        fmt.Sprintf("sim-%d", time.Now().UnixNano()),
		ConnID:    cfg.ID,
		Status:    "running",
		Topics:    topics,
		Groups:    normalizeNames(req.Groups),
		Count:     req.Count,
		Total:     total,
		Rate:      req.Rate,
		ByTopic:   make([]SimTopicResult, 0, len(topics)),
		StartedAt: time.Now(),
		cancel:    cancel,
	}
	m.mu.Lock()
	m.sims[job.ID] = job
	m.mu.Unlock()

	go m.runSim(ctx, cfg, job, req)
	return job.snapshot(), nil
}

// SimOf 取任务快照（浅拷贝，避免和后台 goroutine 抢字段）。
func (m *Manager) SimOf(jobID string) (*SimJob, error) {
	m.mu.Lock()
	job, ok := m.sims[jobID]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("kafka: 找不到模拟发送任务 %s", jobID)
	}
	return job.snapshot(), nil
}

// CancelSim 取消一个运行中的任务。
func (m *Manager) CancelSim(jobID string) error {
	m.mu.Lock()
	job, ok := m.sims[jobID]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("kafka: 找不到模拟发送任务 %s", jobID)
	}
	job.mu.Lock()
	cancel := job.cancel
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// WatchSim 订阅模拟发送任务进度：返回当前快照、后续快照通道与取消订阅函数。
// 通道缓冲 4 条，接收方跟不上时丢弃旧进度，避免阻塞发送 goroutine。
func (m *Manager) WatchSim(jobID string) (*SimJob, <-chan *SimJob, func()) {
	m.mu.Lock()
	job, ok := m.sims[jobID]
	m.mu.Unlock()
	if !ok {
		return nil, nil, func() {}
	}
	job.mu.Lock()
	snap := job.snapshotLocked()
	// 已结束的任务不会再通知订阅者：直接返回一个已关闭的通道。
	if snap.FinishedAt != nil {
		job.mu.Unlock()
		done := make(chan *SimJob)
		close(done)
		return snap, done, func() {}
	}
	ch := make(chan *SimJob, 4)
	if job.watchers == nil {
		job.watchers = map[chan *SimJob]struct{}{}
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

// runSim 后台执行：先记基线 lag，再按速率发消息，最后再取一次 lag。
func (m *Manager) runSim(ctx context.Context, cfg *conn.ConnConfig, job *SimJob, req SimRequest) {
	client, err := m.getClient(cfg)
	if err != nil {
		finishJob(job, "error", err.Error())
		return
	}
	job.setBaseline(m.simLagSnapshot(ctx, cfg, job.Groups, job.Topics))

	keyTpl := strings.TrimSpace(req.KeyTemplate)
	valTpl := req.ValueTemplate
	if strings.TrimSpace(valTpl) == "" {
		valTpl = builtinValueTpl
	}
	var interval time.Duration
	if req.Rate > 0 {
		interval = time.Second / time.Duration(req.Rate)
	}
	var seq int64
	results := make([]SimTopicResult, len(job.Topics))
	for i, topic := range job.Topics {
		results[i].Topic = topic
	}
	var sent, failed uint64

	// 轮询主题发送：主题之间交替，rate 是「总速率」，这样多主题时每个主题都能看到数据
	for round := 0; round < job.Count; round++ {
		for i, topic := range job.Topics {
			if ctx.Err() != nil {
				job.progress(results, sent, failed)
				finishJob(job, "cancelled", "")
				return
			}
			n := atomic.AddInt64(&seq, 1)
			rec := &kgo.Record{
				Topic: topic,
				Value: []byte(expandTemplate(valTpl, n, topic)),
			}
			// Key 模板留空＝真正无 key（nil），这样分区按轮询分散，
			// 而不是被空字节串哈希死在同一分区。
			if keyTpl != "" {
				rec.Key = []byte(expandTemplate(keyTpl, n, topic))
			}
			if req.Partition >= 0 {
				p := req.Partition
				rec.Partition = p
			}
			for k, v := range req.Headers {
				rec.Headers = append(rec.Headers, kgo.RecordHeader{Key: k, Value: []byte(expandTemplate(v, n, topic))})
			}
			if err := client.ProduceSync(ctx, rec).FirstErr(); err != nil {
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
	// lag 变化要等 broker 侧提交位点，后台再采样一次（不阻塞任务完成状态）
	time.Sleep(1500 * time.Millisecond)
	job.setFinal(m.simLagSnapshot(context.Background(), cfg, job.Groups, job.Topics))
}

// progress 写入发送进度（拷贝 results，避免和快照读取共用切片），并通知订阅者。
func (job *SimJob) progress(results []SimTopicResult, sent, failed uint64) {
	job.mu.Lock()
	job.ByTopic = append([]SimTopicResult{}, results...)
	job.Sent = sent
	job.Failed = failed
	job.notifyLocked()
	job.mu.Unlock()
}

// notifyLocked 向所有订阅者推送一份快照。调用方须持有 job.mu。
//
// 通道满时淘汰最旧的一条再写入最新快照：只丢弃旧进度没关系，但终态快照
// 必须排在通道里，否则接收方可能只看到 running 就等不到结束通知。
func (job *SimJob) notifyLocked() {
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

func (job *SimJob) setBaseline(rows []SimGroupLag) {
	job.mu.Lock()
	job.Baseline = rows
	job.mu.Unlock()
}

func (job *SimJob) setFinal(rows []SimGroupLag) {
	job.mu.Lock()
	job.Final = rows
	job.mu.Unlock()
}

// snapshotLocked 返回一份可安全序列化的副本。调用方须持有 job.mu。
func (job *SimJob) snapshotLocked() *SimJob {
	// 字段级构造：直接 *job 会连带复制 mu（copylocks），cancel/watchers 也不该带出。
	cp := &SimJob{
		ID:        job.ID,
		ConnID:    job.ConnID,
		Status:    job.Status,
		Topics:    append([]string{}, job.Topics...),
		Groups:    append([]string{}, job.Groups...),
		Count:     job.Count,
		Total:     job.Total,
		Rate:      job.Rate,
		Sent:      job.Sent,
		Failed:    job.Failed,
		ByTopic:   append([]SimTopicResult{}, job.ByTopic...),
		Baseline:  append([]SimGroupLag{}, job.Baseline...),
		Final:     append([]SimGroupLag{}, job.Final...),
		Err:       job.Err,
		StartedAt: job.StartedAt,
	}
	if job.FinishedAt != nil {
		t := *job.FinishedAt
		cp.FinishedAt = &t
	}
	return cp
}

// snapshot 返回一份可安全序列化的副本。
func (job *SimJob) snapshot() *SimJob {
	job.mu.Lock()
	defer job.mu.Unlock()
	return job.snapshotLocked()
}

func finishJob(job *SimJob, status, errMsg string) {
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

// sweepSims 清理超过保留期的已结束模拟任务，避免注册表无限增长。
func (m *Manager) sweepSims() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for id, job := range m.sims {
		// FinishedAt 由任务 goroutine 在 job.mu 下写入，读取必须使用同一把锁。
		job.mu.Lock()
		expired := job.FinishedAt != nil && now.Sub(*job.FinishedAt) > simJobKeepAlive
		job.mu.Unlock()
		if expired {
			delete(m.sims, id)
		}
	}
}

// simLagSnapshot 汇总指定组在指定主题上的 lag；组不存在时当作 0，不阻断发送。
func (m *Manager) simLagSnapshot(ctx context.Context, cfg *conn.ConnConfig, groups, topics []string) []SimGroupLag {
	out := []SimGroupLag{}
	if len(groups) == 0 {
		return out
	}
	topicSet := map[string]bool{}
	for _, t := range topics {
		topicSet[t] = true
	}
	for _, g := range groups {
		ctx2, cancel := context.WithTimeout(ctx, 8*time.Second)
		rows, err := m.GroupLags(ctx2, cfg, g)
		cancel()
		if err != nil {
			continue
		}
		sum := map[string]int64{}
		for _, r := range rows {
			if topicSet[r.Topic] {
				sum[r.Topic] += r.Lag
			}
		}
		for _, t := range topics {
			out = append(out, SimGroupLag{Group: g, Topic: t, Lag: sum[t]})
		}
	}
	return out
}

// builtinValueTpl 没填 Value 时用的内置 JSON，保证消息一定可读。
// 只作用于 Value：Key 留空就是「无 key」，不能拿 JSON 兜底。
const builtinValueTpl = `{"seq":{{seq}},"ts":"{{ts}}","topic":"{{topic}}","note":"omni-console 测试数据"}`

// expandTemplate 展开模板占位符：{{seq}} {{uuid}} {{ts}} {{topic}}。
func expandTemplate(tpl string, seq int64, topic string) string {
	r := strings.NewReplacer(
		"{{seq}}", fmt.Sprintf("%d", seq),
		"{{uuid}}", randomHex(8),
		"{{ts}}", time.Now().Format("2006-01-02T15:04:05.000Z07:00"),
		"{{topic}}", topic,
		"{{partition}}", "",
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

func normalizeNames(in []string) []string {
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

// listTopicsOf 取主题 -> 分区数，用于发送前的存在性校验。
func listTopicsOf(client *kgo.Client) (map[string]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	listed, err := kadm.NewClient(client).ListTopics(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for name, t := range listed {
		out[name] = len(t.Partitions)
	}
	return out, nil
}
