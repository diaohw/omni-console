package kafka

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"

	"omni-console/engine/internal/conn"
)

// Topics 返回主题及分区数。
func (m *Manager) Topics(ctx context.Context, cfg *conn.ConnConfig) ([]TopicInfo, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	listed, err := admin.ListTopics(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := make([]TopicInfo, 0, len(listed))
	for name, t := range listed {
		out = append(out, TopicInfo{
			Name:       name,
			Partitions: len(t.Partitions),
			Internal:   t.IsInternal,
		})
	}
	return out, nil
}

// TopicStat 主题容量估算：消息条数 = Σ(每个分区 end - start)，另带副本数与内部主题标记。
type TopicStat struct {
	Topic      string `json:"topic"`
	Partitions int    `json:"partitions"`
	Replicas   int    `json:"replicas"` // 副本数（取分区 0 的副本数）
	Messages   int64  `json:"messages"`
	Internal   bool   `json:"internal"`
}

// TopicStats 估算每个主题的消息量。
// Kafka 不存总条数，只能对每个分区问 start/end offset 相减；只做条数，不做字节容量
// （字节数需要逐段读日志，代价太大）。
func (m *Manager) TopicStats(ctx context.Context, cfg *conn.ConnConfig) ([]TopicStat, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	listed, err := admin.ListTopics(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	names := make([]string, 0, len(listed))
	for n := range listed {
		names = append(names, n)
	}
	sort.Strings(names)
	starts, _ := admin.ListStartOffsets(ctx, names...)
	ends, err := admin.ListEndOffsets(ctx, names...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := make([]TopicStat, 0, len(names))
	for _, name := range names {
		t := listed[name]
		stat := TopicStat{Topic: name, Partitions: len(t.Partitions), Internal: t.IsInternal}
		for _, p := range t.Partitions {
			if stat.Replicas == 0 {
				stat.Replicas = len(p.Replicas)
			}
			start := int64(0)
			if so, ok := starts[name][p.Partition]; ok && so.Err == nil {
				start = so.Offset
			}
			if eo, ok := ends[name][p.Partition]; ok && eo.Err == nil && eo.Offset > start {
				stat.Messages += eo.Offset - start
			}
		}
		out = append(out, stat)
	}
	return out, nil
}

// PartitionAssignment 一个分区的副本放置（重分配用）。
type PartitionAssignment struct {
	Topic     string  `json:"topic"`
	Partition int32   `json:"partition"`
	Replicas  []int32 `json:"replicas"`
	Current   []int32 `json:"current"`
}

// PlanReassign 生成副本重分配建议：在存活 broker 上按分区轮询摆放，副本数沿用当前值。
// 只生成计划，不落任何改动——想执行必须把这份计划显式提交给 ApplyReassign。
func (m *Manager) PlanReassign(ctx context.Context, cfg *conn.ConnConfig, topic string) ([]PartitionAssignment, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return nil, fmt.Errorf("kafka: 主题名不能为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	meta, err := admin.BrokerMetadata(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	if len(meta.Brokers) == 0 {
		return nil, fmt.Errorf("kafka: 集群没有可用 broker")
	}
	brokers := make([]int32, 0, len(meta.Brokers))
	for _, b := range meta.Brokers {
		brokers = append(brokers, b.NodeID)
	}
	sort.Slice(brokers, func(i, j int) bool { return brokers[i] < brokers[j] })

	listed, err := admin.ListTopics(ctx, topic)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	t, ok := listed[topic]
	if !ok {
		return nil, fmt.Errorf("kafka: 主题 %q 不存在", topic)
	}
	parts := make([]int32, 0, len(t.Partitions))
	for _, p := range t.Partitions {
		parts = append(parts, p.Partition)
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i] < parts[j] })

	out := make([]PartitionAssignment, 0, len(parts))
	for _, p := range parts {
		cur := t.Partitions[p].Replicas
		rf := len(cur)
		if rf == 0 {
			rf = 1
		}
		if rf > len(brokers) {
			rf = len(brokers)
		}
		replicas := make([]int32, 0, rf)
		for i := 0; i < rf; i++ {
			replicas = append(replicas, brokers[(int(p)+i)%len(brokers)])
		}
		out = append(out, PartitionAssignment{
			Topic:     topic,
			Partition: p,
			Replicas:  replicas,
			Current:   cur,
		})
	}
	return out, nil
}

// ApplyReassign 执行副本重分配。assignments 为空时先按 PlanReassign 生成一份再执行，
// 这样前端「一键均衡」只需一次调用，但计划一定先返回给用户看过（dryRun=true）。
func (m *Manager) ApplyReassign(ctx context.Context, cfg *conn.ConnConfig, topic string, assignments []PartitionAssignment, dryRun bool) ([]PartitionAssignment, error) {
	plan := assignments
	if len(plan) == 0 {
		var err error
		plan, err = m.PlanReassign(ctx, cfg, topic)
		if err != nil {
			return nil, err
		}
	}
	if dryRun {
		return plan, nil
	}
	req := kadm.AlterPartitionAssignmentsReq{}
	for _, a := range plan {
		if len(a.Replicas) == 0 {
			return nil, fmt.Errorf("kafka: %s-%d 没有指定副本", a.Topic, a.Partition)
		}
		req.Assign(a.Topic, a.Partition, a.Replicas)
	}
	if len(req) == 0 {
		return nil, fmt.Errorf("kafka: 没有需要重分配的分区")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	resps, err := admin.AlterPartitionAssignments(ctx, req)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	var firstErr error
	resps.Each(func(r kadm.AlterPartitionAssignmentsResponse) {
		if r.Err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s-%d: %w", r.Topic, r.Partition, r.Err)
		}
	})
	if firstErr != nil {
		return nil, Explain(cfg, firstErr)
	}
	return plan, nil
}

// ElectLeaders 触发一次 leader 选举。preferred=true 走首选副本选举（把 leader 挪回
// 副本列表第一位），false 走可用副本选举（用于首选副本不可用的场景，可能丢数据）。
func (m *Manager) ElectLeaders(ctx context.Context, cfg *conn.ConnConfig, topic string, partitions []int32, preferred bool) ([]string, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return nil, fmt.Errorf("kafka: 主题名不能为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	listed, err := admin.ListTopics(ctx, topic)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	t, ok := listed[topic]
	if !ok {
		return nil, fmt.Errorf("kafka: 主题 %q 不存在", topic)
	}
	target := kadm.TopicsSet{}
	want := map[int32]bool{}
	for _, p := range partitions {
		want[p] = true
	}
	for _, p := range t.Partitions {
		if len(want) > 0 && !want[p.Partition] {
			continue
		}
		target.Add(topic, p.Partition)
	}
	if len(target) == 0 {
		return nil, fmt.Errorf("kafka: 没有匹配到需要选举的分区")
	}
	how := kadm.ElectPreferredReplica
	if !preferred {
		how = kadm.ElectLiveReplica
	}
	resps, err := admin.ElectLeaders(ctx, how, target)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := []string{}
	var firstErr error
	for _, parts := range resps {
		for _, r := range parts {
			if r.Err != nil {
				// 已经是首选 leader 时 broker 报 ELECTION_NOT_NEEDED，这不是失败
				if errors.Is(r.Err, kerr.ElectionNotNeeded) {
					out = append(out, fmt.Sprintf("%s-%d", r.Topic, r.Partition))
					continue
				}
				if firstErr == nil {
					firstErr = fmt.Errorf("%s-%d: %w", r.Topic, r.Partition, r.Err)
				}
				continue
			}
			out = append(out, fmt.Sprintf("%s-%d", r.Topic, r.Partition))
		}
	}
	sort.Strings(out)
	if firstErr != nil {
		return out, Explain(cfg, firstErr)
	}
	return out, nil
}

// DeleteTopics 批量删除主题，逐个返回失败原因，不因一个失败中断整批。
func (m *Manager) DeleteTopics(ctx context.Context, cfg *conn.ConnConfig, names []string) ([]string, map[string]string, error) {
	if len(names) == 0 {
		return nil, nil, fmt.Errorf("kafka: 没有指定要删除的主题")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, nil, err
	}
	admin := kadm.NewClient(client)
	resps, err := admin.DeleteTopics(ctx, names...)
	if err != nil {
		return nil, nil, Explain(cfg, err)
	}
	ok := []string{}
	failed := map[string]string{}
	for _, name := range names {
		if r, found := resps[name]; found {
			if r.Err != nil {
				failed[name] = Explain(cfg, r.Err).Error()
			} else {
				ok = append(ok, name)
			}
		} else {
			failed[name] = "未收到删除结果"
		}
	}
	return ok, failed, nil
}

// Cluster 返回集群概览：cluster id、controller、broker 列表与主题数。
func (m *Manager) Cluster(ctx context.Context, cfg *conn.ConnConfig) (*ClusterInfo, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	meta, err := admin.BrokerMetadata(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	topics, _ := admin.ListTopics(ctx)
	out := &ClusterInfo{
		ClusterID:  meta.Cluster,
		Controller: meta.Controller,
		Bootstrap:  brokersOf(cfg),
		TopicCount: len(topics),
		ZooKeeper:  strings.TrimSpace(cfg.Extra["zookeeper"]),
		Brokers:    make([]BrokerInfo, 0, len(meta.Brokers)),
	}
	for _, b := range meta.Brokers {
		rack := ""
		if b.Rack != nil {
			rack = *b.Rack
		}
		out.Brokers = append(out.Brokers, BrokerInfo{
			NodeID:     b.NodeID,
			Host:       b.Host,
			Port:       b.Port,
			Rack:       rack,
			Controller: b.NodeID == meta.Controller,
		})
	}
	return out, nil
}

// CreateTopic 新建主题。partitions / replication 传 0 时按 1 处理。
func (m *Manager) CreateTopic(ctx context.Context, cfg *conn.ConnConfig, name string, partitions int32, replication int16) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("kafka: 主题名不能为空")
	}
	if partitions <= 0 {
		partitions = 1
	}
	if replication <= 0 {
		replication = 1
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	_, err = admin.CreateTopic(ctx, partitions, replication, nil, name)
	return Explain(cfg, err)
}

// DeleteTopic 删除主题，数据不可恢复。
func (m *Manager) DeleteTopic(ctx context.Context, cfg *conn.ConnConfig, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("kafka: 主题名不能为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	resp, err := admin.DeleteTopic(ctx, name)
	if err != nil {
		return Explain(cfg, err)
	}
	return Explain(cfg, resp.Err)
}

// RecordTrim 一条 DeleteRecords 的结果（dryRun 时是预览）。
type RecordTrim struct {
	Topic        string `json:"topic"`
	Partition    int32  `json:"partition"`
	LowWatermark int64  `json:"lowWatermark"`
}

// DeleteRecords 把主题指定分区 low watermark 之前的消息删掉（不可恢复）。
// upTo 为空且 toEnd=true 时清空整个主题；dryRun 只算不删。
func (m *Manager) DeleteRecords(ctx context.Context, cfg *conn.ConnConfig, topic string, upTo map[int32]int64, toEnd, dryRun bool) ([]RecordTrim, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return nil, fmt.Errorf("kafka: 主题名不能为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	ends, err := admin.ListEndOffsets(ctx, topic)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	if _, ok := ends[topic]; !ok {
		return nil, fmt.Errorf("kafka: 主题 %q 不存在", topic)
	}
	starts, _ := admin.ListStartOffsets(ctx, topic)

	offsets := kadm.Offsets{}
	out := []RecordTrim{}
	for p, eo := range ends[topic] {
		target, ok := upTo[p]
		if toEnd {
			target, ok = eo.Offset, true
		}
		if !ok {
			continue
		}
		start := int64(0)
		if so, ok := starts[topic][p]; ok && so.Offset > start {
			start = so.Offset
		}
		if target < start {
			return nil, fmt.Errorf("kafka: 分区 %d 的目标 offset %d 小于当前最早 offset %d", p, target, start)
		}
		if target > eo.Offset {
			return nil, fmt.Errorf("kafka: 分区 %d 的目标 offset %d 超过末尾 offset %d", p, target, eo.Offset)
		}
		if target == start {
			continue // 没有可删的数据
		}
		if offsets[topic] == nil {
			offsets[topic] = map[int32]kadm.Offset{}
		}
		offsets[topic][p] = kadm.Offset{Topic: topic, Partition: p, At: target}
		out = append(out, RecordTrim{Topic: topic, Partition: p, LowWatermark: target})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Partition < out[j].Partition })
	if dryRun || len(offsets) == 0 {
		return out, nil
	}
	resps, err := admin.DeleteRecords(ctx, offsets)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	for t, ps := range resps {
		for p, r := range ps {
			if r.Err != nil {
				return nil, Explain(cfg, fmt.Errorf("%s-%d: %w", t, p, r.Err))
			}
		}
	}
	return out, nil
}

// TopicConfig 主题配置项。Source 用中文说明这条值从哪来（默认 / 动态覆盖）。
type TopicConfig struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Default   string `json:"default"`
	Source    string `json:"source"`
	ReadOnly  bool   `json:"readOnly"`
	Sensitive bool   `json:"sensitive"`
}

// configSourceLabel 把 kmsg.ConfigSource 的数字翻译成人话，避免前端再依赖 kmsg。
func configSourceLabel(src int8) string {
	switch src {
	case 0:
		return "未知"
	case 1:
		return "主题动态配置"
	case 2:
		return "broker 动态配置"
	case 3:
		return "broker 动态默认值"
	case 4:
		return "broker 静态配置"
	case 5:
		return "默认值"
	case 6:
		return "broker 日志配置"
	}
	return "其他"
}

// TopicConfigs 读取主题的全部配置项。
func (m *Manager) TopicConfigs(ctx context.Context, cfg *conn.ConnConfig, topic string) ([]TopicConfig, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return nil, fmt.Errorf("kafka: 主题名不能为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	rcs, err := admin.DescribeTopicConfigs(ctx, topic)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	for _, rc := range rcs {
		if rc.Name != topic {
			continue
		}
		if rc.Err != nil {
			return nil, Explain(cfg, rc.Err)
		}
		out := make([]TopicConfig, 0, len(rc.Configs))
		for _, c := range rc.Configs {
			value := ""
			if c.Value != nil {
				value = *c.Value
			}
			def := ""
			if n := len(c.Synonyms); n > 0 && c.Synonyms[n-1].Value != nil {
				def = *c.Synonyms[n-1].Value
			}
			out = append(out, TopicConfig{
				Key:       c.Key,
				Value:     value,
				Default:   def,
				Source:    configSourceLabel(int8(c.Source)),
				Sensitive: c.Sensitive,
			})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
		return out, nil
	}
	return nil, fmt.Errorf("kafka: 未取到主题 %q 的配置", topic)
}

// ConfigEntry 一条配置修改。Value 为 nil 表示删除这条覆盖、回退到默认值。
type ConfigEntry struct {
	Name  string  `json:"name"`
	Value *string `json:"value"`
}

// AlterTopicConfigs 增量修改主题配置（只动传入的键，其余保持不变）。
func (m *Manager) AlterTopicConfigs(ctx context.Context, cfg *conn.ConnConfig, topic string, entries []ConfigEntry) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return fmt.Errorf("kafka: 主题名不能为空")
	}
	if len(entries) == 0 {
		return fmt.Errorf("kafka: 没有要修改的配置项")
	}
	alters := make([]kadm.AlterConfig, 0, len(entries))
	for _, e := range entries {
		name := strings.TrimSpace(e.Name)
		if name == "" {
			continue
		}
		if e.Value == nil {
			alters = append(alters, kadm.AlterConfig{Op: kadm.DeleteConfig, Name: name})
			continue
		}
		v := *e.Value
		alters = append(alters, kadm.AlterConfig{Op: kadm.SetConfig, Name: name, Value: &v})
	}
	if len(alters) == 0 {
		return fmt.Errorf("kafka: 没有有效的配置项")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	resps, err := admin.AlterTopicConfigs(ctx, alters, topic)
	if err != nil {
		return Explain(cfg, err)
	}
	for _, r := range resps {
		if r.Name == topic {
			return Explain(cfg, r.Err)
		}
	}
	return nil
}

// IncreasePartitions 把主题分区数扩到 total（只允许增加）。
func (m *Manager) IncreasePartitions(ctx context.Context, cfg *conn.ConnConfig, topic string, total int32) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return fmt.Errorf("kafka: 主题名不能为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	meta, err := admin.Metadata(ctx, topic)
	if err != nil {
		return Explain(cfg, err)
	}
	detail, ok := meta.Topics[topic]
	if !ok {
		return fmt.Errorf("kafka: 主题 %q 不存在", topic)
	}
	cur := int32(len(detail.Partitions))
	if total <= cur {
		return fmt.Errorf("kafka: 主题 %s 当前 %d 个分区，新分区数必须大于它", topic, cur)
	}
	resps, err := admin.CreatePartitions(ctx, int(total-cur), topic)
	if err != nil {
		return Explain(cfg, err)
	}
	if r, ok := resps[topic]; ok {
		return Explain(cfg, r.Err)
	}
	return nil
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
		return nil, Explain(cfg, err)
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
