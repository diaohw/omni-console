package kafka

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/twmb/franz-go/pkg/kadm"

	"omni-console/engine/internal/conn"
)

// PartitionHealth 单个分区的健康状态（用于 URP / ISR 收缩统计）。
type PartitionHealth struct {
	Topic     string  `json:"topic"`
	Partition int32   `json:"partition"`
	Leader    int32   `json:"leader"`
	Replicas  []int32 `json:"replicas"`
	ISR       []int32 `json:"isr"`
	Offline   bool    `json:"offline"` // leader == -1
}

// ClusterHealth 集群分区健康概览。
type ClusterHealth struct {
	TotalPartitions int               `json:"totalPartitions"`
	UnderReplicated []PartitionHealth `json:"underReplicated"` // ISR < 副本数，仍有 leader
	Offline         []PartitionHealth `json:"offline"`         // 没有 leader，不可读写
	IsrShrunk       []PartitionHealth `json:"isrShrunk"`       // ISR 少了副本（含 offline）
}

// ClusterHealthOf 汇总副本不足与 ISR 收缩的分区。
// 「ISR 收缩」在 Kafka 里等价于 ISR 数量 < 副本数量；offline 是 leader = -1 的极端情况。
func (m *Manager) ClusterHealthOf(ctx context.Context, cfg *conn.ConnConfig) (*ClusterHealth, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	listed, err := admin.ListTopics(ctx)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := &ClusterHealth{UnderReplicated: []PartitionHealth{}, Offline: []PartitionHealth{}, IsrShrunk: []PartitionHealth{}}
	for name, t := range listed {
		for _, p := range t.Partitions {
			out.TotalPartitions++
			ph := PartitionHealth{
				Topic:     name,
				Partition: p.Partition,
				Leader:    p.Leader,
				Replicas:  p.Replicas,
				ISR:       p.ISR,
			}
			if p.Leader < 0 {
				ph.Offline = true
				out.Offline = append(out.Offline, ph)
				out.IsrShrunk = append(out.IsrShrunk, ph)
				continue
			}
			if len(p.ISR) < len(p.Replicas) {
				out.UnderReplicated = append(out.UnderReplicated, ph)
				out.IsrShrunk = append(out.IsrShrunk, ph)
			}
		}
	}
	sortHealth := func(s []PartitionHealth) {
		sort.Slice(s, func(i, j int) bool {
			if s[i].Topic != s[j].Topic {
				return s[i].Topic < s[j].Topic
			}
			return s[i].Partition < s[j].Partition
		})
	}
	sortHealth(out.UnderReplicated)
	sortHealth(out.Offline)
	sortHealth(out.IsrShrunk)
	return out, nil
}

// BrokerConfig 一条 broker 级配置。
type BrokerConfig struct {
	Broker    int32  `json:"broker"`
	Key       string `json:"key"`
	Value     string `json:"value"`
	Source    string `json:"source"`
	ReadOnly  bool   `json:"readOnly"`
	Sensitive bool   `json:"sensitive"`
}

// BrokerConfigs 读取 broker 级配置（只读项在前端置灰）。
func (m *Manager) BrokerConfigs(ctx context.Context, cfg *conn.ConnConfig, brokers []int32) ([]BrokerConfig, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	if len(brokers) == 0 {
		// DescribeBrokerConfigs 不给 broker 时什么都不会返回，这里先枚举全部 broker
		bs, err := admin.ListBrokers(ctx)
		if err != nil {
			return nil, Explain(cfg, err)
		}
		for _, b := range bs {
			brokers = append(brokers, b.NodeID)
		}
	}
	res, err := admin.DescribeBrokerConfigs(ctx, brokers...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := []BrokerConfig{}
	for _, rc := range res {
		if rc.Err != nil {
			continue
		}
		node, _ := strconv.ParseInt(rc.Name, 10, 32)
		for _, c := range rc.Configs {
			v := ""
			if c.Value != nil {
				v = *c.Value
			}
			src := configSourceLabel(int8(c.Source))
			out = append(out, BrokerConfig{
				Broker: int32(node),
				Key:    c.Key,
				Value:  v,
				Source: src,
				// 静态配置要重启 broker 才能生效，界面上按「只读」处理
				ReadOnly:  strings.Contains(src, "静态"),
				Sensitive: c.Sensitive,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Broker != out[j].Broker {
			return out[i].Broker < out[j].Broker
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// AlterBrokerConfigs 修改指定 broker 的动态配置；value 传空串表示恢复默认。
func (m *Manager) AlterBrokerConfigs(ctx context.Context, cfg *conn.ConnConfig, broker int32, entries []ConfigEntry) error {
	if len(entries) == 0 {
		return fmt.Errorf("kafka: 没有要修改的配置")
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	alts := make([]kadm.AlterConfig, 0, len(entries))
	for _, e := range entries {
		if strings.TrimSpace(e.Name) == "" {
			return fmt.Errorf("kafka: 配置名不能为空")
		}
		if e.Value == nil {
			alts = append(alts, kadm.AlterConfig{Op: kadm.DeleteConfig, Name: e.Name})
			continue
		}
		v := *e.Value
		alts = append(alts, kadm.AlterConfig{Op: kadm.SetConfig, Name: e.Name, Value: &v})
	}
	resps, err := admin.AlterBrokerConfigs(ctx, alts, broker)
	if err != nil {
		return Explain(cfg, err)
	}
	var firstErr error
	for _, r := range resps {
		if r.Err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", r.Name, r.Err)
		}
	}
	return Explain(cfg, firstErr)
}

// LogDir broker 日志目录占用。
type LogDir struct {
	Broker int32  `json:"broker"`
	Path   string `json:"path"`
	Total  int64  `json:"total"`
	Free   int64  `json:"free"`
	Used   int64  `json:"used"`
}

// LogDirs 读取每个 broker 的日志目录与磁盘占用。
func (m *Manager) LogDirs(ctx context.Context, cfg *conn.ConnConfig) ([]LogDir, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	res, err := admin.DescribeAllLogDirs(ctx, kadm.TopicsSet{})
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := []LogDir{}
	for node, dirs := range res {
		for _, d := range dirs {
			if d.Err != nil {
				continue
			}
			out = append(out, LogDir{
				Broker: node,
				Path:   d.Dir,
				Total:  d.TotalBytes,
				Free:   d.UsableBytes,
				Used:   d.Size(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Broker != out[j].Broker {
			return out[i].Broker < out[j].Broker
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// ACLRule 一条 ACL。
type ACLRule struct {
	Principal    string `json:"principal"`
	Host         string `json:"host"`
	ResourceType string `json:"resourceType"`
	ResourceName string `json:"resourceName"`
	Operation    string `json:"operation"`
	Permission   string `json:"permission"`
	Pattern      string `json:"pattern"`
}

// ACLs 列出所有 ACL。需要 broker 开启 authorizer，否则会返回空列表或错误。
func (m *Manager) ACLs(ctx context.Context, cfg *conn.ConnConfig) ([]ACLRule, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	admin := kadm.NewClient(client)
	b := kadm.ACLBuilder{}
	b.AnyResource().Allow().Deny().Operations(kadm.OpAny)
	res, err := admin.DescribeACLs(ctx, &b)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	out := []ACLRule{}
	for _, fr := range res {
		if fr.Err != nil {
			continue
		}
		for _, d := range fr.Described {
			rule := ACLRule{
				Principal:    d.Principal,
				Host:         d.Host,
				ResourceName: d.Name,
				ResourceType: d.Type.String(),
				Operation:    d.Operation.String(),
				Permission:   d.Permission.String(),
				Pattern:      d.Pattern.String(),
			}
			out = append(out, rule)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ResourceType != out[j].ResourceType {
			return out[i].ResourceType < out[j].ResourceType
		}
		if out[i].ResourceName != out[j].ResourceName {
			return out[i].ResourceName < out[j].ResourceName
		}
		return out[i].Principal < out[j].Principal
	})
	return out, nil
}

// ACLRequest 新增/删除 ACL 的输入。
type ACLRequest struct {
	Principal    string `json:"principal"`
	Host         string `json:"host"`
	ResourceType string `json:"resourceType"` // topic / group / cluster
	ResourceName string `json:"resourceName"`
	Operation    string `json:"operation"`  // read/write/create/delete/alter/describe/all
	Permission   string `json:"permission"` // allow / deny
	Pattern      string `json:"pattern"`    // literal / prefixed
}

var aclOps = map[string]kadm.ACLOperation{
	"any":      kadm.OpAny,
	"all":      kadm.OpAll,
	"read":     kadm.OpRead,
	"write":    kadm.OpWrite,
	"create":   kadm.OpCreate,
	"delete":   kadm.OpDelete,
	"alter":    kadm.OpAlter,
	"describe": kadm.OpDescribe,
}

func buildACL(req ACLRequest, forCreate bool) (*kadm.ACLBuilder, error) {
	b := kadm.ACLBuilder{}
	principal := strings.TrimSpace(req.Principal)
	if principal == "" {
		return nil, fmt.Errorf("kafka: principal 不能为空")
	}
	if !strings.HasPrefix(principal, "User:") {
		principal = "User:" + principal
	}
	host := strings.TrimSpace(req.Host)
	if host == "" {
		host = "*"
	}
	switch strings.ToLower(strings.TrimSpace(req.Permission)) {
	case "allow", "":
		b.Allow(principal).AllowHosts(host)
	case "deny":
		b.Deny(principal).DenyHosts(host)
	default:
		return nil, fmt.Errorf("kafka: 不支持的权限类型 %q（allow / deny）", req.Permission)
	}
	rt := strings.ToLower(strings.TrimSpace(req.ResourceType))
	name := strings.TrimSpace(req.ResourceName)
	switch rt {
	case "topic":
		if name == "" {
			return nil, fmt.Errorf("kafka: 资源为 topic 时必须给主题名")
		}
		b.Topics(name)
	case "group":
		if name == "" {
			return nil, fmt.Errorf("kafka: 资源为 group 时必须给组名")
		}
		b.Groups(name)
	case "cluster":
		b.Clusters()
	case "":
		return nil, fmt.Errorf("kafka: 资源类型不能为空")
	default:
		return nil, fmt.Errorf("kafka: 不支持的资源类型 %q（topic / group / cluster）", req.ResourceType)
	}
	if p := strings.ToLower(strings.TrimSpace(req.Pattern)); p == "prefixed" {
		b.ResourcePatternType(kadm.ACLPatternPrefixed)
	}
	op, ok := aclOps[strings.ToLower(strings.TrimSpace(req.Operation))]
	if !ok {
		return nil, fmt.Errorf("kafka: 不支持的操作 %q", req.Operation)
	}
	if forCreate && (op == kadm.OpAny || op == kadm.OpUnknown) {
		return nil, fmt.Errorf("kafka: 新建 ACL 必须指定具体操作，不能用 any")
	}
	b.Operations(op)
	return &b, nil
}

// CreateACL 新建一条 ACL。
func (m *Manager) CreateACL(ctx context.Context, cfg *conn.ConnConfig, req ACLRequest) error {
	b, err := buildACL(req, true)
	if err != nil {
		return err
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	res, err := admin.CreateACLs(ctx, b)
	if err != nil {
		return Explain(cfg, err)
	}
	var firstErr error
	for _, r := range res {
		if r.Err != nil && firstErr == nil {
			firstErr = r.Err
		}
	}
	return Explain(cfg, firstErr)
}

// DeleteACL 按同样条件删除匹配到的 ACL。
func (m *Manager) DeleteACL(ctx context.Context, cfg *conn.ConnConfig, req ACLRequest) error {
	b, err := buildACL(req, false)
	if err != nil {
		return err
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	admin := kadm.NewClient(client)
	res, err := admin.DeleteACLs(ctx, b)
	if err != nil {
		return Explain(cfg, err)
	}
	var firstErr error
	for _, r := range res {
		if r.Err != nil && firstErr == nil {
			firstErr = r.Err
		}
	}
	return Explain(cfg, firstErr)
}
