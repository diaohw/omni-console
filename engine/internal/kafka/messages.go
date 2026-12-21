package kafka

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"omni-console/engine/internal/conn"
)

// Produce 向主题生产一条消息。
func (m *Manager) Produce(ctx context.Context, cfg *conn.ConnConfig, topic, key, value string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	rec := &kgo.Record{Topic: topic, Value: []byte(value)}
	// 空 key 必须留 nil：[]byte("") 是非 nil 的空字节串，Kafka 会当成「有 key 但长度为 0」，
	// 消费端看到的是空串而不是「无 key」，且会固定哈希到同一分区。
	if key != "" {
		rec.Key = []byte(key)
	}
	res := client.ProduceSync(ctx, rec)
	return Explain(cfg, res.FirstErr())
}

// Messages 从指定 offset（offset<=0 表示 earliest）消费主题的 limit 条消息。
func (m *Manager) Messages(ctx context.Context, cfg *conn.ConnConfig, topic string, offset int64, limit int) ([]Message, error) {
	return m.MessagesQuery(ctx, cfg, MessageQuery{Topic: topic, Offset: offset, Limit: limit})
}

// MessageQuery 消息浏览参数。
//   - Offset：起始位点，<=0 表示从最早开始
//   - Timestamp：>0 时按时间点解析每个分区的起始位点（优先于 Offset）
//   - Partition：nil 表示所有分区
//   - Reverse：true 表示「只看最近的」，返回 limit 条并按时间从新到旧排
//   - BeforeMs：Reverse 下用于翻更早一页，只取时间戳严格早于该毫秒值的消息
type MessageQuery struct {
	Topic     string `json:"topic"`
	Offset    int64  `json:"offset"`
	Timestamp int64  `json:"timestamp"`
	Partition *int32 `json:"partition"`
	Limit     int    `json:"limit"`
	Reverse   bool   `json:"reverse"`
	BeforeMs  int64  `json:"beforeMs"`
}

// MessagesQuery 是 Messages 的完整版：支持时间点跳转、单分区筛选、跨分区按时间排序。
func (m *Manager) MessagesQuery(ctx context.Context, cfg *conn.ConnConfig, q MessageQuery) ([]Message, error) {
	if q.Limit <= 0 {
		q.Limit = 50
	}
	base, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(base)
	starts, err := admin.ListStartOffsets(ctx, q.Topic)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	ends, err := admin.ListEndOffsets(ctx, q.Topic)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	if parts, ok := ends[q.Topic]; !ok || len(parts) == 0 {
		return nil, fmt.Errorf("kafka: 主题 %q 不存在或没有可用分区", q.Topic)
	}
	if q.Partition != nil {
		if _, ok := ends[q.Topic][*q.Partition]; !ok {
			return nil, fmt.Errorf("kafka: 主题 %q 没有分区 %d", q.Topic, *q.Partition)
		}
	}
	// 时间点跳转：问 broker 每个分区「该时间之后的第一条」在哪个 offset
	var byTime kadm.ListedOffsets
	if q.Timestamp > 0 {
		byTime, err = admin.ListOffsetsAfterMilli(ctx, q.Timestamp, q.Topic)
		if err != nil {
			return nil, Explain(cfg, err)
		}
	}
	// 倒序翻页：kadm 只有 afterMilli，它给出「第一条 ts>=before 的位点」，
	// 这个位点正好是「严格早于 before 那部分数据」的右开边界。
	var byBefore kadm.ListedOffsets
	if q.Reverse && q.BeforeMs > 0 {
		byBefore, err = admin.ListOffsetsAfterMilli(ctx, q.BeforeMs, q.Topic)
		if err != nil {
			return nil, Explain(cfg, err)
		}
	}

	assign := map[string]map[int32]kgo.Offset{q.Topic: {}}
	var available int64
	for p, eo := range ends[q.Topic] {
		if q.Partition != nil && p != *q.Partition {
			continue
		}
		start := starts[q.Topic][p].Offset
		var from int64
		if q.Reverse {
			// 倒序浏览：每个分区只读末尾（或 before 之前）的 limit 条，
			// 合并后再按时间裁一次，拿到全局最近的 limit 条。
			bound := eo.Offset
			if q.BeforeMs > 0 {
				if lo, ok := byBefore.Lookup(q.Topic, p); ok && lo.Err == nil {
					bound = lo.Offset
				}
			}
			if bound <= start {
				continue
			}
			from = bound - int64(q.Limit)
			if from < start {
				from = start
			}
			available += bound - from
		} else {
			from = start
			if q.Offset < 0 {
				// 负数 offset 表示「从最新一条开始」：tail 轮询靠这个只看新写入的数据。
				// 取末尾 limit 条而不是仅最后一条：两轮轮询之间可能写入多条，
				// 只读最后一条会把中间的消息永久漏掉，多返回的历史由前端按 partition+offset 去重。
				from = eo.Offset - int64(q.Limit)
				if from < start {
					from = start
				}
			}
			if q.Timestamp > 0 {
				if lo, ok := byTime.Lookup(q.Topic, p); ok && lo.Err == nil && lo.Offset > from {
					from = lo.Offset
				}
			}
			if q.Offset > from {
				from = q.Offset
			}
			if eo.Offset > from {
				available += eo.Offset - from
			}
		}
		assign[q.Topic][p] = kgo.NewOffset().At(from)
	}
	if available == 0 {
		return []Message{}, nil
	}
	limit := q.Limit
	if int64(limit) > available {
		limit = int(available)
	}
	// 倒序跨分区时每个分区都可能贡献 limit 条，收集上限要放宽，最后统一裁剪
	collect := limit
	if q.Reverse && q.Partition == nil {
		collect = limit * len(assign[q.Topic])
	}

	consumerOpts, err := ClientOpts(cfg, m.tunnel)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	opts := append(consumerOpts, kgo.ConsumePartitions(assign))
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	defer cl.Close()

	pollCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out := []Message{}
	for len(out) < collect {
		fetches := cl.PollFetches(pollCtx)
		if fetches.IsClientClosed() {
			break
		}
		var fetchErr error
		fetches.EachError(func(_ string, _ int32, e error) {
			if errors.Is(e, context.DeadlineExceeded) || errors.Is(e, context.Canceled) {
				return
			}
			if fetchErr == nil {
				fetchErr = e
			}
		})
		if fetchErr != nil {
			return nil, Explain(cfg, fetchErr)
		}
		fetches.EachRecord(func(r *kgo.Record) {
			if len(out) < collect {
				out = append(out, recordToMessage(r))
			}
		})
		if fetches.NumRecords() == 0 {
			break
		}
	}
	// 多分区时 broker 是按分区批返回的，这里统一按时间排一次，读起来才像一条时间线
	if q.Partition == nil || q.Reverse {
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Timestamp != out[j].Timestamp {
				return out[i].Timestamp < out[j].Timestamp
			}
			if out[i].Partition != out[j].Partition {
				return out[i].Partition < out[j].Partition
			}
			return out[i].Offset < out[j].Offset
		})
	}
	if q.Reverse {
		// 翻页边界是「第一条时间 >= before 的消息」的位点，同毫秒的会被一起读进来，这里再滤一遍
		if q.BeforeMs > 0 {
			kept := out[:0]
			for _, msg := range out {
				if msg.Timestamp < q.BeforeMs {
					kept = append(kept, msg)
				}
			}
			out = kept
		}
		if len(out) > limit {
			out = out[len(out)-limit:]
		}
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}

// SearchResult 服务端搜索结果。Scanned 是实际扫过的条数，Truncated 表示达到上限提前收工。
type SearchResult struct {
	Messages  []Message `json:"messages"`
	Scanned   int       `json:"scanned"`
	Truncated bool      `json:"truncated"`
}

// SearchMessages 服务端扫描主题，按关键字匹配 key / value / header。
// 上限双保险：命中够 limit 条、或扫过 maxScan 条、或 ctx 到期就停——
// Kafka 没有索引，无界扫描会把整个主题读一遍，必须给前端一个可解释的边界。
func (m *Manager) SearchMessages(ctx context.Context, cfg *conn.ConnConfig, topic, query, field string, limit, maxScan int) (*SearchResult, error) {
	topic = strings.TrimSpace(topic)
	query = strings.TrimSpace(query)
	if topic == "" {
		return nil, fmt.Errorf("kafka: 主题名不能为空")
	}
	if query == "" {
		return nil, fmt.Errorf("kafka: 搜索关键字不能为空")
	}
	if limit <= 0 {
		limit = 100
	}
	if maxScan <= 0 {
		maxScan = 5000
	}
	field = strings.ToLower(strings.TrimSpace(field))
	switch field {
	case "", "any":
		field = "any"
	case "key", "value", "header":
	default:
		return nil, fmt.Errorf("kafka: 不支持的搜索范围 %q（可选 any / key / value / header）", field)
	}
	base, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(base)
	ends, err := admin.ListEndOffsets(ctx, topic)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	if _, ok := ends[topic]; !ok {
		return nil, fmt.Errorf("kafka: 主题 %q 不存在", topic)
	}
	starts, _ := admin.ListStartOffsets(ctx, topic)
	assign := map[string]map[int32]kgo.Offset{topic: {}}
	var total int64
	for p := range ends[topic] {
		assign[topic][p] = kgo.NewOffset().At(starts[topic][p].Offset)
		if ends[topic][p].Offset > starts[topic][p].Offset {
			total += ends[topic][p].Offset - starts[topic][p].Offset
		}
	}
	consumerOpts, err := ClientOpts(cfg, m.tunnel)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	opts := append(consumerOpts, kgo.ConsumePartitions(assign), kgo.FetchMaxBytes(16<<20))
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	defer cl.Close()

	needle := strings.ToLower(query)
	res := &SearchResult{Messages: []Message{}}
	// 每个分区都读到自己当时的末尾就算扫完；否则最后一次 PollFetches 会空等到 ctx 超时
	for {
		if ctx.Err() != nil || res.Scanned >= maxScan || len(res.Messages) >= limit || int64(res.Scanned) >= total {
			res.Truncated = ctx.Err() == nil && (res.Scanned >= maxScan || len(res.Messages) >= limit)
			break
		}
		fetches := cl.PollFetches(ctx)
		if fetches.IsClientClosed() {
			break
		}
		var fetchErr error
		fetches.EachError(func(_ string, _ int32, e error) {
			if errors.Is(e, context.DeadlineExceeded) || errors.Is(e, context.Canceled) {
				return
			}
			if fetchErr == nil {
				fetchErr = e
			}
		})
		if fetchErr != nil {
			return nil, Explain(cfg, fetchErr)
		}
		got := 0
		fetches.EachRecord(func(r *kgo.Record) {
			got++
			if res.Scanned >= maxScan || len(res.Messages) >= limit {
				return
			}
			res.Scanned++
			if recordMatches(r, needle, field) {
				res.Messages = append(res.Messages, recordToMessage(r))
			}
		})
		if got == 0 {
			// 已经读到末尾，没有更多数据了
			break
		}
	}
	sort.SliceStable(res.Messages, func(i, j int) bool {
		if res.Messages[i].Timestamp != res.Messages[j].Timestamp {
			return res.Messages[i].Timestamp > res.Messages[j].Timestamp
		}
		return res.Messages[i].Offset > res.Messages[j].Offset
	})
	return res, nil
}

func recordMatches(r *kgo.Record, needle, field string) bool {
	switch field {
	case "key":
		return strings.Contains(strings.ToLower(string(r.Key)), needle)
	case "value":
		return strings.Contains(strings.ToLower(string(r.Value)), needle)
	case "header":
		for _, h := range r.Headers {
			if strings.Contains(strings.ToLower(h.Key), needle) ||
				strings.Contains(strings.ToLower(string(h.Value)), needle) {
				return true
			}
		}
		return false
	}
	if strings.Contains(strings.ToLower(string(r.Key)), needle) ||
		strings.Contains(strings.ToLower(string(r.Value)), needle) {
		return true
	}
	for _, h := range r.Headers {
		if strings.Contains(strings.ToLower(h.Key), needle) ||
			strings.Contains(strings.ToLower(string(h.Value)), needle) {
			return true
		}
	}
	return false
}

func recordToMessage(r *kgo.Record) Message {
	headers := make([]Header, 0, len(r.Headers))
	for _, h := range r.Headers {
		headers = append(headers, Header{Key: h.Key, Value: string(h.Value)})
	}
	return Message{
		Topic:     r.Topic,
		Partition: r.Partition,
		Offset:    r.Offset,
		Key:       string(r.Key),
		Value:     string(r.Value),
		Timestamp: r.Timestamp.UnixMilli(),
		Headers:   headers,
	}
}

// StreamMessages 从「当前末尾」开始消费主题，把之后新写入的消息逐批回调，
// 直到 ctx 取消或回调返回错误。
//
// 用于实时接收（SSE）：先用 AtEnd() 定位到各分区末尾，因此不会把历史消息
// 重放一遍，语义就是「从打开这一刻起的新消息」。没有新消息时也会回调一次
// 空批次（PollFetches 最多等 FetchMaxWait），调用方据此发心跳。
func (m *Manager) StreamMessages(
	ctx context.Context,
	cfg *conn.ConnConfig,
	topic string,
	partition *int32,
	onBatch func([]Message) error,
) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return fmt.Errorf("kafka: 主题名不能为空")
	}
	base, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(base)
	ends, err := admin.ListEndOffsets(ctx, topic)
	if err != nil {
		return Explain(cfg, err)
	}
	parts, ok := ends[topic]
	if !ok || len(parts) == 0 {
		return fmt.Errorf("kafka: 主题 %q 不存在或没有可用分区", topic)
	}
	assign := map[int32]kgo.Offset{}
	if partition != nil {
		if _, ok := parts[*partition]; !ok {
			return fmt.Errorf("kafka: 主题 %q 没有分区 %d", topic, *partition)
		}
		assign[*partition] = kgo.NewOffset().AtEnd()
	} else {
		for p := range parts {
			assign[p] = kgo.NewOffset().AtEnd()
		}
	}
	consumerOpts, err := ClientOpts(cfg, m.tunnel)
	if err != nil {
		return Explain(cfg, err)
	}
	opts := append(consumerOpts, kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{topic: assign}))
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return Explain(cfg, err)
	}
	defer cl.Close()

	for {
		fetches := cl.PollFetches(ctx)
		if ctx.Err() != nil || fetches.IsClientClosed() {
			return nil
		}
		var fetchErr error
		fetches.EachError(func(_ string, _ int32, e error) {
			if errors.Is(e, context.DeadlineExceeded) || errors.Is(e, context.Canceled) {
				return
			}
			if fetchErr == nil {
				fetchErr = e
			}
		})
		if fetchErr != nil {
			return Explain(cfg, fetchErr)
		}
		batch := make([]Message, 0, fetches.NumRecords())
		fetches.EachRecord(func(r *kgo.Record) {
			batch = append(batch, recordToMessage(r))
		})
		if err := onBatch(batch); err != nil {
			return err
		}
	}
}
