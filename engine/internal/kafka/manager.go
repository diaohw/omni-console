// Package kafka 提供 Kafka 元数据浏览与消息查看能力。
package kafka

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"omni-console/engine/internal/conn"
)

// TopicInfo 主题信息。
type TopicInfo struct {
	Name       string `json:"name"`
	Partitions int    `json:"partitions"`
}

// Message 消息记录。
type Message struct {
	Topic     string `json:"topic"`
	Partition int32  `json:"partition"`
	Offset    int64  `json:"offset"`
	Key       string `json:"key"`
	Value     string `json:"value"`
	Timestamp int64  `json:"timestamp"`
}

// PartitionInfo 分区详情。
type PartitionInfo struct {
	Partition int32   `json:"partition"`
	Leader    int32   `json:"leader"`
	Replicas  []int32 `json:"replicas"`
	ISR       []int32 `json:"isr"`
	EndOffset int64   `json:"endOffset"`
}

// GroupLag 消费者组消费位点。
type GroupLag struct {
	Group     string `json:"group"`
	Topic     string `json:"topic"`
	Partition int32  `json:"partition"`
	Offset    int64  `json:"offset"`
	Lag       int64  `json:"lag"`
}

// Manager Kafka 管理器。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*kgo.Client
}

// NewManager 构造 Kafka 管理器。
func NewManager() *Manager {
	return &Manager{clients: map[string]*kgo.Client{}}
}

// clientOpts 组装客户端参数：种子节点、SASL 认证、短轮询等待。
// 认证机制取 Extra["saslMechanism"]：plain（默认）/ scram-sha-256 / scram-sha-512；
// 未填 User 视为无认证集群，不启用 SASL。
func (m *Manager) clientOpts(cfg *conn.ConnConfig) []kgo.Opt {
	opts := []kgo.Opt{
		kgo.SeedBrokers(cfg.Address()),
		// 交互式浏览消息不应长等，500ms 无新数据即视为当前批次结束
		kgo.FetchMaxWait(500 * time.Millisecond),
	}
	if cfg.User == "" {
		return opts
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Extra["saslMechanism"])) {
	case "scram-sha-256", "scram256":
		opts = append(opts, kgo.SASL(scram.Auth{User: cfg.User, Pass: cfg.Password}.AsSha256Mechanism()))
	case "scram-sha-512", "scram512":
		opts = append(opts, kgo.SASL(scram.Auth{User: cfg.User, Pass: cfg.Password}.AsSha512Mechanism()))
	default:
		opts = append(opts, kgo.SASL(plain.Auth{User: cfg.User, Pass: cfg.Password}.AsMechanism()))
	}
	return opts
}

func (m *Manager) getClient(cfg *conn.ConnConfig) (*kgo.Client, error) {
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.clients[cfg.ID]
		m.mu.RUnlock()
		if ok {
			return c, nil
		}
	}
	client, err := kgo.NewClient(m.clientOpts(cfg)...)
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return client, nil
	}
	// 并发首连可能已写入缓存，复用已有客户端并关掉本次多余的
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[cfg.ID]; ok {
		client.Close()
		return existed, nil
	}
	m.clients[cfg.ID] = client
	return client, nil
}

// Topics 返回主题及分区数。
func (m *Manager) Topics(ctx context.Context, cfg *conn.ConnConfig) ([]TopicInfo, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	listed, err := admin.ListTopics(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TopicInfo, 0, len(listed))
	for name, t := range listed {
		out = append(out, TopicInfo{Name: name, Partitions: len(t.Partitions)})
	}
	return out, nil
}

// Groups 返回消费者组名列表。
func (m *Manager) Groups(ctx context.Context, cfg *conn.ConnConfig) ([]string, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	groups, err := admin.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(groups))
	for name := range groups {
		out = append(out, name)
	}
	return out, nil
}

// TopicPartitions 返回主题各分区的 leader/replica/ISR 与末尾 offset。
func (m *Manager) TopicPartitions(ctx context.Context, cfg *conn.ConnConfig, topic string) ([]PartitionInfo, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	metadata, err := admin.Metadata(ctx, topic)
	if err != nil {
		return nil, err
	}
	endOffsets, _ := admin.ListEndOffsets(ctx, topic)
	t, ok := metadata.Topics[topic]
	if !ok {
		return []PartitionInfo{}, nil
	}
	out := make([]PartitionInfo, 0, len(t.Partitions))
	for _, p := range t.Partitions {
		end := int64(0)
		if eo, ok := endOffsets[topic][p.Partition]; ok {
			end = eo.Offset
		}
		out = append(out, PartitionInfo{
			Partition: p.Partition,
			Leader:    p.Leader,
			Replicas:  p.Replicas,
			ISR:       p.ISR,
			EndOffset: end,
		})
	}
	return out, nil
}

// Produce 向主题生产一条消息。
func (m *Manager) Produce(ctx context.Context, cfg *conn.ConnConfig, topic, key, value string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	res := client.ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte(key), Value: []byte(value)})
	return res.FirstErr()
}

// GroupLags 返回消费者组各分区的消费位点与 lag。
func (m *Manager) GroupLags(ctx context.Context, cfg *conn.ConnConfig, group string) ([]GroupLag, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	fetched, err := admin.FetchOffsets(ctx, group)
	if err != nil {
		return nil, err
	}
	endOffsets, _ := admin.ListEndOffsets(ctx)
	out := []GroupLag{}
	for topic, parts := range fetched {
		for p, o := range parts {
			end := int64(0)
			if eo, ok := endOffsets[topic][p]; ok {
				end = eo.Offset
			}
			lag := end - o.At
			if lag < 0 {
				lag = 0
			}
			out = append(out, GroupLag{
				Group:     group,
				Topic:     topic,
				Partition: p,
				Offset:    o.At,
				Lag:       lag,
			})
		}
	}
	return out, nil
}

// Messages 从指定 offset（offset<=0 表示 earliest）消费主题的 limit 条消息。
// 先用元数据算出可读条数：主题为空立即返回，不再空转轮询。
func (m *Manager) Messages(ctx context.Context, cfg *conn.ConnConfig, topic string, offset int64, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 50
	}
	base, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(base)
	starts, err := admin.ListStartOffsets(ctx, topic)
	if err != nil {
		return nil, err
	}
	ends, err := admin.ListEndOffsets(ctx, topic)
	if err != nil {
		return nil, err
	}
	if parts, ok := ends[topic]; !ok || len(parts) == 0 {
		return nil, fmt.Errorf("kafka: 主题 %q 不存在或没有可用分区", topic)
	}

	assign := map[string]map[int32]kgo.Offset{topic: {}}
	var available int64
	for p, eo := range ends[topic] {
		from := starts[topic][p].Offset
		if offset > from {
			from = offset
		}
		if eo.Offset > from {
			available += eo.Offset - from
		}
		assign[topic][p] = kgo.NewOffset().At(from)
	}
	if available == 0 {
		return []Message{}, nil
	}
	if int64(limit) > available {
		limit = int(available)
	}

	opts := append(m.clientOpts(cfg), kgo.ConsumePartitions(assign))
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, err
	}
	defer cl.Close()

	pollCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out := []Message{}
	for len(out) < limit {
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
			return nil, fetchErr
		}
		fetches.EachRecord(func(r *kgo.Record) {
			if len(out) < limit {
				out = append(out, Message{
					Topic:     r.Topic,
					Partition: r.Partition,
					Offset:    r.Offset,
					Key:       string(r.Key),
					Value:     string(r.Value),
					Timestamp: r.Timestamp.UnixMilli(),
				})
			}
		})
		if fetches.NumRecords() == 0 {
			break
		}
	}
	return out, nil
}

// Close 关闭所有客户端。
func (m *Manager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]*kgo.Client{}
	m.mu.Unlock()
	for _, c := range clients {
		c.Close()
	}
}
