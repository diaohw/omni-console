package kafka

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/twmb/franz-go/pkg/kadm"

	"omni-console/engine/internal/conn"
)

// Groups 返回消费者组名列表。
func (m *Manager) Groups(ctx context.Context, cfg *conn.ConnConfig) ([]string, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	groups, err := admin.ListGroups(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := make([]string, 0, len(groups))
	for name := range groups {
		out = append(out, name)
	}
	return out, nil
}

// GroupMembers 汇总所有消费者组及其实时客户端成员。
// 没有成员的组也会返回一行（客户端已下线，但位点还留着），便于识别可清理的空组。
func (m *Manager) GroupMembers(ctx context.Context, cfg *conn.ConnConfig) ([]GroupMember, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	described, err := admin.DescribeGroups(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := make([]GroupMember, 0, len(described))
	for name, g := range described {
		state := g.State
		if g.Err != nil {
			state = "ERROR: " + g.Err.Error()
		}
		if len(g.Members) == 0 {
			out = append(out, GroupMember{
				Group:        name,
				State:        state,
				Coordinator:  g.Coordinator.NodeID,
				Protocol:     g.Protocol,
				ProtocolType: g.ProtocolType,
				MemberCount:  0,
				Topics:       []string{},
				Partitions:   []string{},
			})
			continue
		}
		for _, mem := range g.Members {
			instance := ""
			if mem.InstanceID != nil {
				instance = *mem.InstanceID
			}
			topics := []string{}
			parts := []string{}
			if c, ok := mem.Assigned.AsConsumer(); ok {
				seen := map[string]bool{}
				for _, t := range c.Topics {
					if !seen[t.Topic] {
						seen[t.Topic] = true
						topics = append(topics, t.Topic)
					}
					for _, p := range t.Partitions {
						parts = append(parts, fmt.Sprintf("%s-%d", t.Topic, p))
					}
				}
			}
			out = append(out, GroupMember{
				Group:        name,
				State:        state,
				MemberID:     mem.MemberID,
				InstanceID:   instance,
				ClientID:     mem.ClientID,
				ClientHost:   mem.ClientHost,
				Topics:       topics,
				Partitions:   parts,
				Protocol:     g.Protocol,
				ProtocolType: g.ProtocolType,
				MemberCount:  len(g.Members),
				Coordinator:  g.Coordinator.NodeID,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].ClientID < out[j].ClientID
	})
	return out, nil
}

// DeleteGroup 删除消费者组（连同已提交位点）。
// 组内仍有活跃成员时 broker 会返回 NON_EMPTY_GROUP，由 Explain 原样带出。
func (m *Manager) DeleteGroup(ctx context.Context, cfg *conn.ConnConfig, group string) error {
	group = strings.TrimSpace(group)
	if group == "" {
		return fmt.Errorf("kafka: 消费者组名不能为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	resps, err := admin.DeleteGroups(ctx, group)
	if err != nil {
		return Explain(cfg, err)
	}
	if resp, ok := resps[group]; ok {
		return Explain(cfg, resp.Err)
	}
	return fmt.Errorf("kafka: 未收到消费者组 %s 的删除结果", group)
}

// OffsetResetRequest 重置消费者组位点的参数。
// Strategy 取值：earliest / latest / offset / timestamp。
// Topic 为空时对该组已提交过位点的所有主题生效。
type OffsetResetRequest struct {
	Group      string  `json:"group"`
	Topic      string  `json:"topic"`
	Partitions []int32 `json:"partitions"`
	Strategy   string  `json:"strategy"`
	Offset     int64   `json:"offset"`
	Timestamp  int64   `json:"timestamp"`
	DryRun     bool    `json:"dryRun"`
}

// OffsetResetResult 单个分区的重置结果（dryRun 时是预览）。
type OffsetResetResult struct {
	Topic     string `json:"topic"`
	Partition int32  `json:"partition"`
	From      int64  `json:"from"`
	To        int64  `json:"to"`
}

// ResetGroupOffsets 把消费者组的已提交位点重置到最早/最新/指定 offset/指定时间点。
// 走 OffsetCommit，效果与 kafka-consumer-groups --reset-offsets 一致；
// 组里有活跃消费者时 broker 会拒绝（该组正在被消费，先停掉消费端）。
func (m *Manager) ResetGroupOffsets(ctx context.Context, cfg *conn.ConnConfig, req OffsetResetRequest) ([]OffsetResetResult, error) {
	group := strings.TrimSpace(req.Group)
	if group == "" {
		return nil, fmt.Errorf("kafka: 消费者组名不能为空")
	}
	strategy := strings.ToLower(strings.TrimSpace(req.Strategy))
	switch strategy {
	case "earliest", "latest", "offset", "timestamp":
	default:
		return nil, fmt.Errorf("kafka: 不支持的位点重置方式 %q（可选 earliest / latest / offset / timestamp）", req.Strategy)
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)

	current, err := admin.FetchOffsets(ctx, group)
	if err != nil {
		return nil, Explain(cfg, err)
	}

	// 目标主题：显式指定优先，否则取该组提交过位点的主题
	topics := []string{}
	if req.Topic != "" {
		topics = []string{req.Topic}
	} else {
		for t := range current {
			topics = append(topics, t)
		}
		sort.Strings(topics)
	}
	if len(topics) == 0 {
		return nil, fmt.Errorf("kafka: 消费者组 %s 没有已提交的位点，请先指定主题", group)
	}

	// 先把目标位点算出来（earliest/latest/timestamp 需要问 broker）
	var listed kadm.ListedOffsets
	switch strategy {
	case "earliest":
		listed, err = admin.ListStartOffsets(ctx, topics...)
	case "latest":
		listed, err = admin.ListEndOffsets(ctx, topics...)
	case "timestamp":
		if req.Timestamp <= 0 {
			return nil, fmt.Errorf("kafka: 按时间重置需要提供毫秒时间戳")
		}
		listed, err = admin.ListOffsetsAfterMilli(ctx, req.Timestamp, topics...)
	}
	if err != nil {
		return nil, Explain(cfg, err)
	}

	want := map[int32]bool{}
	for _, p := range req.Partitions {
		want[p] = true
	}

	offsets := kadm.Offsets{}
	out := []OffsetResetResult{}
	for _, topic := range topics {
		parts := map[int32]kadm.Partition{}
		// 分区集合以 broker 上报的为准，避免对不存在的分区提交位点
		if detail, ok := listed[topic]; ok {
			for p := range detail {
				parts[p] = kadm.Partition{Topic: topic, Partition: p}
			}
		}
		if len(parts) == 0 {
			// offset 策略不依赖 listed（用户直接给值），退化为用当前已提交的分区
			for p := range current[topic] {
				parts[p] = kadm.Partition{Topic: topic, Partition: p}
			}
		}
		for p := range parts {
			if len(want) > 0 && !want[p] {
				continue
			}
			from := int64(-1)
			if cur, ok := current.Lookup(topic, p); ok {
				from = cur.At
			}
			var to int64
			if strategy == "offset" {
				to = req.Offset
			} else {
				lo, ok := listed.Lookup(topic, p)
				if !ok || lo.Err != nil || lo.Offset < 0 {
					// 时间点之后没有消息（或分区不可用）时跳过，不写入 -1
					continue
				}
				to = lo.Offset
			}
			if offsets[topic] == nil {
				offsets[topic] = map[int32]kadm.Offset{}
			}
			offsets[topic][p] = kadm.Offset{Topic: topic, Partition: p, At: to}
			out = append(out, OffsetResetResult{Topic: topic, Partition: p, From: from, To: to})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Topic != out[j].Topic {
			return out[i].Topic < out[j].Topic
		}
		return out[i].Partition < out[j].Partition
	})
	if req.DryRun || len(offsets) == 0 {
		return out, nil
	}
	resps, err := admin.CommitOffsets(ctx, group, offsets)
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

// OffsetRow 位点导入的一行：目标主题、分区、要提交的 offset。
type OffsetRow struct {
	Topic     string `json:"topic"`
	Partition int32  `json:"partition"`
	Offset    int64  `json:"offset"`
}

// ImportGroupOffsets 按给定清单提交消费者组位点（用于位点 CSV 导入 / 迁移）。
// 会先校验每个分区是否存在于 broker、offset 是否落在 [earliest, end] 区间，
// 越界直接拒绝而不是让组跳到不可读的位置。
func (m *Manager) ImportGroupOffsets(ctx context.Context, cfg *conn.ConnConfig, group string, rows []OffsetRow, dryRun bool) ([]OffsetResetResult, error) {
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, fmt.Errorf("kafka: 消费者组名不能为空")
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("kafka: 导入内容为空")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	current, err := admin.FetchOffsets(ctx, group)
	if err != nil && !isGroupNotFound(err) {
		return nil, Explain(cfg, err)
	}
	byTopic := map[string][]int32{}
	for _, r := range rows {
		t := strings.TrimSpace(r.Topic)
		if t == "" {
			return nil, fmt.Errorf("kafka: 导入行缺少主题名")
		}
		byTopic[t] = append(byTopic[t], r.Partition)
	}
	topics := make([]string, 0, len(byTopic))
	for t := range byTopic {
		topics = append(topics, t)
	}
	sort.Strings(topics)
	starts, err := admin.ListStartOffsets(ctx, topics...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	ends, err := admin.ListEndOffsets(ctx, topics...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	offsets := kadm.Offsets{}
	out := []OffsetResetResult{}
	for _, r := range rows {
		t := strings.TrimSpace(r.Topic)
		se, ok := ends[t]
		if !ok {
			return nil, fmt.Errorf("kafka: 主题 %q 不存在", t)
		}
		eo, ok := se[r.Partition]
		if !ok || eo.Err != nil {
			return nil, fmt.Errorf("kafka: 主题 %q 没有分区 %d", t, r.Partition)
		}
		start := int64(0)
		if so, ok := starts[t][r.Partition]; ok && so.Err == nil {
			start = so.Offset
		}
		if r.Offset < start || r.Offset > eo.Offset {
			return nil, fmt.Errorf("kafka: %s-%d 的 offset %d 超出可读区间 [%d, %d]", t, r.Partition, r.Offset, start, eo.Offset)
		}
		from := int64(-1)
		if cur, ok := current.Lookup(t, r.Partition); ok {
			from = cur.At
		}
		if offsets[t] == nil {
			offsets[t] = map[int32]kadm.Offset{}
		}
		offsets[t][r.Partition] = kadm.Offset{Topic: t, Partition: r.Partition, At: r.Offset}
		out = append(out, OffsetResetResult{Topic: t, Partition: r.Partition, From: from, To: r.Offset})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Topic != out[j].Topic {
			return out[i].Topic < out[j].Topic
		}
		return out[i].Partition < out[j].Partition
	})
	if dryRun {
		return out, nil
	}
	resps, err := admin.CommitOffsets(ctx, group, offsets)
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

func isGroupNotFound(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToUpper(err.Error()), "GROUP_ID_NOT_FOUND")
}

// CleanEmptyGroups 批量删除没有活跃成员的消费者组（客户端下线后留下的空组），
// 默认 dryRun 只列出候选，避免误删正在准备的组。
func (m *Manager) CleanEmptyGroups(ctx context.Context, cfg *conn.ConnConfig, dryRun bool) ([]string, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	described, err := admin.DescribeGroups(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	empty := []string{}
	for name, g := range described {
		if g.Err != nil {
			continue
		}
		// Empty 是「没有成员但还留着位点」，Dead 是已废弃，两种都可以清
		if g.State == "Empty" || g.State == "Dead" || len(g.Members) == 0 {
			empty = append(empty, name)
		}
	}
	sort.Strings(empty)
	if dryRun || len(empty) == 0 {
		return empty, nil
	}
	resps, err := admin.DeleteGroups(ctx, empty...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	failed := []string{}
	for _, name := range empty {
		if r, ok := resps[name]; ok && r.Err != nil {
			failed = append(failed, fmt.Sprintf("%s(%s)", name, r.Err.Error()))
		}
	}
	if len(failed) > 0 {
		return empty, fmt.Errorf("kafka: 部分空组删除失败：%s", strings.Join(failed, "; "))
	}
	return empty, nil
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
		return nil, Explain(cfg, err)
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
