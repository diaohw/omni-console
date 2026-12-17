// Package kafka 提供 Kafka 元数据浏览与消息查看能力。
package kafka

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
	"omni-console/engine/internal/tlsutil"
)

// TopicInfo 主题信息。
type TopicInfo struct {
	Name       string `json:"name"`
	Partitions int    `json:"partitions"`
	Internal   bool   `json:"internal"`
}

// Message 消息记录。
type Message struct {
	Topic     string   `json:"topic"`
	Partition int32    `json:"partition"`
	Offset    int64    `json:"offset"`
	Key       string   `json:"key"`
	Value     string   `json:"value"`
	Timestamp int64    `json:"timestamp"`
	Headers   []Header `json:"headers"`
}

// Header 消息头（Kafka record headers）。
type Header struct {
	Key   string `json:"key"`
	Value string `json:"value"`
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

// BrokerInfo 集群中的一个 broker 节点。
type BrokerInfo struct {
	NodeID     int32  `json:"nodeId"`
	Host       string `json:"host"`
	Port       int32  `json:"port"`
	Rack       string `json:"rack"`
	Controller bool   `json:"controller"`
}

// ClusterInfo 集群概览：上报的元数据 + 当前连接实际使用的引导节点。
// 后者很有用：advertised.listeners 与客户端填写的地址不一致时，
// 对比「我填的」和「broker 报的」就能立刻看出问题。
type ClusterInfo struct {
	ClusterID  string       `json:"clusterId"`
	Controller int32        `json:"controller"`
	Brokers    []BrokerInfo `json:"brokers"`
	Bootstrap  []string     `json:"bootstrap"`
	TopicCount int          `json:"topicCount"`
	// ZooKeeper 为可选的展示字段：Kafka 2.x ZK 模式集群的元数据由 ZK 维护，
	// 客户端连接不需要它，这里只把用户填的地址回显出来，方便对照。
	ZooKeeper string `json:"zookeeper"`
}

// GroupMember 消费者组的成员（也就是真正意义上的「客户端」）：
// clientID 是应用起的名字，clientHost 是它所在机器，assigned 是它分到的分区。
type GroupMember struct {
	Group       string   `json:"group"`
	State       string   `json:"state"`
	MemberID    string   `json:"memberId"`
	InstanceID  string   `json:"instanceId"`
	ClientID    string   `json:"clientId"`
	ClientHost  string   `json:"clientHost"`
	Topics      []string `json:"topics"`
	Partitions  []string `json:"partitions"` // 形如 "topic-0"，是该成员实际分到的分区
	Protocol    string   `json:"protocol"`   // 分区分配策略，如 range / cooperative-sticky
	ProtocolType string  `json:"protocolType"`
	MemberCount int      `json:"memberCount"` // 组内成员数；空组为 0
	Coordinator int32    `json:"coordinator"`
}

// 超时与重试的默认值。
//
// franz-go 的 RetryTimeout 默认是 0，含义是「失败就一直重试」：
// broker 地址写错、advertised.listeners 返回内网地址、SASL 被拒时，
// admin 请求会一直重试到上游 HTTP 超时，前端只能看到笼统的「请求超时」。
// 所以这里必须给出明确上限，并用 Explain 把底层错误翻译成可操作提示。
const (
	defaultPort         = 9092
	defaultDialTimeout  = 8 * time.Second
	defaultRetryTimeout = 15 * time.Second
	testTimeout         = 10 * time.Second
)

// cached 缓存条目。
// 指纹变化说明连接参数被改过（改地址/改账号/改认证机制），
// 旧客户端连的仍是旧 broker，继续复用只会让新配置看起来「一直超时」。
type cached struct {
	fp     string
	client *kgo.Client
}

// Manager Kafka 管理器。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.Mutex
	clients map[string]cached
	// tunnel 可选的 SSH 隧道函数：配置了跳板机时把引导节点换成本地转发地址
	tunnel func(cfg *conn.ConnConfig, target string) (string, error)
	// sims 模拟发送任务（运行中/已完成），供前端轮询进度
	sims map[string]*SimJob
}

// NewManager 构造 Kafka 管理器。tunnel 为可选 SSH 隧道函数（可为 nil）。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{clients: map[string]cached{}, tunnel: tunnel, sims: map[string]*SimJob{}}
}

// brokersOf 解析引导节点列表。
// 支持：
//   - 单机 host + port（port<=0 时补 9092，避免拼出「host」这种无端口地址导致一直重连）
//   - 逗号/分号/空格分隔的多 broker（host1,host2:9093）
//   - extra["bootstrapServers"] 覆盖，适合容器内外地址不一致的场景
//   - 走 SSH 隧道时，把每个引导节点都映射成本地转发地址（广告地址仍是内网 IP，
//     这里只保证能连上第一个可用的 broker）
func brokersOf(cfg *conn.ConnConfig) []string {
	raw := strings.TrimSpace(cfg.Extra["bootstrapServers"])
	if raw == "" {
		raw = strings.TrimSpace(cfg.Host)
	}
	port := cfg.Port
	if port <= 0 {
		port = defaultPort
	}
	out := make([]string, 0, 3)
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n'
	}) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, ":") {
			part = part + ":" + strconv.Itoa(port)
		} else if strings.Count(part, ":") >= 2 && !strings.HasPrefix(part, "[") {
			// 裸 IPv6 字面量
			part = "[" + part + "]:" + strconv.Itoa(port)
		}
		out = append(out, part)
	}
	if len(out) == 0 {
		out = append(out, "127.0.0.1:"+strconv.Itoa(defaultPort))
	}
	return out
}

// tunnelBrokers 把引导节点换成 SSH 隧道的本地转发地址。
// 隧道函数按 (连接配置, 目标地址) 建转发，失败时保留原地址，
// 由后续拨号错误（Explain 会翻译成中文）来暴露问题。
func tunnelBrokers(cfg *conn.ConnConfig, tunnel func(*conn.ConnConfig, string) (string, error)) []string {
	seeds := brokersOf(cfg)
	if cfg.SSHHost == "" || tunnel == nil {
		return seeds
	}
	out := make([]string, 0, len(seeds))
	for _, seed := range seeds {
		if local, err := tunnel(cfg, seed); err == nil && local != "" {
			out = append(out, local)
			continue
		}
		out = append(out, seed)
	}
	return out
}

// saslMechanismOf 取认证机制：plain（默认）/ scram-sha-256 / scram-sha-512 / none。
func saslMechanismOf(cfg *conn.ConnConfig) string {
	m := strings.ToLower(strings.TrimSpace(cfg.Extra["saslMechanism"]))
	switch m {
	case "", "plain":
		return "plain"
	case "scram-sha-256", "scram256", "scram-256":
		return "scram-sha-256"
	case "scram-sha-512", "scram512", "scram-512":
		return "scram-sha-512"
	case "none", "disabled", "noauth":
		return "none"
	case "oauthbearer", "oauth-bearer", "oauth":
		return "oauthbearer"
	case "kerberos", "gssapi":
		return "kerberos"
	}
	return m
}

// dialTimeoutOf 解析连接超时（秒）：extra["connectTimeout"] 覆盖默认值，限制在 1~30 秒。
func dialTimeoutOf(cfg *conn.ConnConfig) time.Duration {
	if v := strings.TrimSpace(cfg.Extra["connectTimeout"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 30 {
				n = 30
			}
			return time.Duration(n) * time.Second
		}
	}
	return defaultDialTimeout
}

// ClientOpts 组装客户端参数：引导节点、SASL 认证、TLS、超时上限。
// 未填 User（或机制选 none）视为免认证集群，不启用 SASL。
// tunnel 为可选 SSH 隧道函数，配置了跳板机时引导节点会换成本地转发地址。
func ClientOpts(cfg *conn.ConnConfig, tunnel func(*conn.ConnConfig, string) (string, error)) ([]kgo.Opt, error) {
	opts := []kgo.Opt{
		kgo.SeedBrokers(tunnelBrokers(cfg, tunnel)...),
		kgo.ClientID("omni-console"),
		// 交互式浏览消息不应长等，500ms 无新数据即视为当前批次结束
		kgo.FetchMaxWait(500 * time.Millisecond),
		kgo.DialTimeout(dialTimeoutOf(cfg)),
		kgo.RequestTimeoutOverhead(10 * time.Second),
		// 默认「无限重试」会把所有错误都吞成上层超时
		kgo.RetryTimeout(defaultRetryTimeout),
	}
	// TLS：证书校验的 ServerName 用用户填写的真实主机名（走隧道时拨号地址是 127.0.0.1）
	tlsCfg, tlsOn, err := tlsutil.Config(cfg, brokerHostOf(cfg))
	if err != nil {
		return nil, err
	}
	if tlsOn {
		opts = append(opts, kgo.DialTLSConfig(tlsCfg))
	}
	mech := saslMechanismOf(cfg)
	if cfg.User == "" && mech != "oauthbearer" && mech != "kerberos" {
		return opts, nil
	}
	if mech == "none" {
		return opts, nil
	}
	switch mech {
	case "scram-sha-256":
		opts = append(opts, kgo.SASL(scram.Auth{User: cfg.User, Pass: cfg.Password}.AsSha256Mechanism()))
	case "scram-sha-512":
		opts = append(opts, kgo.SASL(scram.Auth{User: cfg.User, Pass: cfg.Password}.AsSha512Mechanism()))
	case "oauthbearer", "oauth":
		m, err := OAuthBearerMechanism(cfg)
		if err != nil {
			return nil, err
		}
		opts = append(opts, kgo.SASL(m))
	case "kerberos", "gssapi":
		m, err := kerberosMechanismOf(cfg)
		if err != nil {
			return nil, err
		}
		opts = append(opts, kgo.SASL(m))
	default:
		opts = append(opts, kgo.SASL(plain.Auth{User: cfg.User, Pass: cfg.Password}.AsMechanism()))
	}
	return opts, nil
}

// brokerHostOf 取第一个引导节点的主机名，作为 TLS ServerName。
func brokerHostOf(cfg *conn.ConnConfig) string {
	seeds := brokersOf(cfg)
	if len(seeds) == 0 {
		return cfg.Host
	}
	if h, _, err := net.SplitHostPort(seeds[0]); err == nil {
		return h
	}
	return seeds[0]
}

// fingerprint 连接参数指纹，用于判断缓存的客户端是否仍然对应当前配置。
func fingerprint(cfg *conn.ConnConfig) string {
	sum := sha256.Sum256([]byte(cfg.Password))
	return strings.Join([]string{
		strings.Join(brokersOf(cfg), ","),
		cfg.User,
		hex.EncodeToString(sum[:6]),
		saslMechanismOf(cfg),
		dialTimeoutOf(cfg).String(),
		// TLS 参数进指纹：改了证书 / 开关 TLS 之后必须重建客户端
		tlsutil.Fingerprint(cfg),
		cfg.SSHHost,
	}, "|")
}

func (m *Manager) getClient(cfg *conn.ConnConfig) (*kgo.Client, error) {
	fp := fingerprint(cfg)
	if cfg.ID != "" {
		m.mu.Lock()
		if c, ok := m.clients[cfg.ID]; ok && c.fp == fp {
			m.mu.Unlock()
			idle.Touch(idleKey(cfg.ID))
			return c.client, nil
		}
		m.mu.Unlock()
	}
	opts, err := ClientOpts(cfg, m.tunnel)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	client, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, Explain(cfg, err)
	}
	if cfg.ID == "" {
		return client, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[cfg.ID]; ok {
		if existed.fp == fp {
			// 并发首连已经建好，复用并关掉本次多余的
			client.Close()
			idle.Touch(idleKey(cfg.ID))
			return existed.client, nil
		}
		// 配置已变更：旧客户端指向旧 broker，必须先关再换
		existed.client.Close()
	}
	m.clients[cfg.ID] = cached{fp: fp, client: client}
	// 登记空闲回收：关掉页面后没有请求再来 Touch，超时即由 janitor 关闭
	id := cfg.ID
	idle.Track(idleKey(id), func() error {
		m.Invalidate(id)
		return nil
	})
	return client, nil
}

// idleKey 空闲登记表的键，跨域共用一张表，用域名做前缀。
func idleKey(id string) string { return "kafka:" + id }

// Invalidate 丢弃某连接的缓存客户端（保存/删除连接后调用，避免复用旧配置）。
func (m *Manager) Invalidate(id string) {
	if id == "" {
		return
	}
	m.mu.Lock()
	c, ok := m.clients[id]
	delete(m.clients, id)
	m.mu.Unlock()
	idle.Drop(idleKey(id))
	if ok {
		c.client.Close()
	}
}

// UnreachableError 表示「连不上 broker」：网络不通、连接超时、DNS 解析失败或认证被拒。
// 这类错误的原因是上游配置或网络，不是本服务内部故障，
// HTTP 层据此返回 502/504 而不是 500，前端也好据此提示用户去改配置。
type UnreachableError struct {
	Timeout bool
	Message string
}

func (e *UnreachableError) Error() string { return e.Message }

// IsUnreachable 判断错误是否属于 broker 不可达，并返回是否为超时。
func IsUnreachable(err error) (timeout bool, ok bool) {
	var u *UnreachableError
	if errors.As(err, &u) {
		return u.Timeout, true
	}
	return false, false
}

func unreachable(timeout bool, format string, args ...any) error {
	return &UnreachableError{Timeout: timeout, Message: fmt.Sprintf(format, args...)}
}

// Explain 把底层错误翻译成可操作的中文提示。
func Explain(cfg *conn.ConnConfig, err error) error {
	if err == nil {
		return nil
	}
	brokers := strings.Join(brokersOf(cfg), ",")
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return unreachable(true, "kafka: 连接 %s 超时，请确认 broker 地址与端口、advertised.listeners 配置以及网络连通性", brokers)
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "sasl") || strings.Contains(msg, "authentication") ||
		strings.Contains(msg, "authenticate"):
		return unreachable(false, "kafka: SASL 认证失败（当前机制 %s），请确认用户名/密码与认证机制是否匹配集群：%v", saslMechanismOf(cfg), err)
	case strings.Contains(msg, "connection refused"):
		return unreachable(false, "kafka: %s 拒绝连接，请检查端口是否开放、是否要求 TLS：%v", brokers, err)
	case strings.Contains(msg, "no such host"), strings.Contains(msg, "server misbehaving"):
		return unreachable(false, "kafka: 无法解析主机 %s：%v", brokers, err)
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "context deadline"),
		strings.Contains(msg, "unable to dial"), strings.Contains(msg, "retry timeout"):
		// franz-go 的 RetryTimeout 兜底错误也是「连不上」，一并归入超时
		return unreachable(true, "kafka: 连接 %s 网络超时（重试 %.0f 秒仍未成功），请确认 broker 地址与端口、advertised.listeners 配置以及网络连通性：%v",
			brokers, defaultRetryTimeout.Seconds(), err)
	// 以下是管理操作（建/删主题、删组）的常见拒绝原因，直接给出人话
	case strings.Contains(msg, "topic already exists"), strings.Contains(msg, "topic_already_exists"):
		return fmt.Errorf("kafka: 主题已存在，请换一个名字：%v", err)
	case strings.Contains(msg, "unknown topic"), strings.Contains(msg, "unknown_topic_or_partition"):
		return fmt.Errorf("kafka: 主题不存在或已被删除：%v", err)
	case strings.Contains(msg, "non-empty group"), strings.Contains(msg, "non_empty_group"):
		return fmt.Errorf("kafka: 消费者组仍有活跃成员，先停掉消费端再删除：%v", err)
	case strings.Contains(msg, "group_id_not_found"), strings.Contains(msg, "group id does not exist"):
		return fmt.Errorf("kafka: 消费者组不存在（可能已被删除，或从未提交过位点）：%v", err)
	case strings.Contains(msg, "invalid replication factor"):
		return fmt.Errorf("kafka: 副本数超过集群可用 broker 数量，请调小副本数：%v", err)
	case strings.Contains(msg, "invalid partitions"), strings.Contains(msg, "invalid_partitions"):
		return fmt.Errorf("kafka: 分区数不合法：%v", err)
	case strings.Contains(msg, "cluster authorization"), strings.Contains(msg, "topic authorization"):
		return fmt.Errorf("kafka: 当前账号没有该操作的权限（ACL），请让管理员授权：%v", err)
	}
	return err
}

// TestConnection 用管理端同一套参数探测集群，供「测试连接」使用。
// 与 Manager 不同，这里不复用缓存，始终按当前表单里的参数新建客户端。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig, tunnel func(*conn.ConnConfig, string) (string, error)) error {
	opts, err := ClientOpts(cfg, tunnel)
	if err != nil {
		return Explain(cfg, err)
	}
	client, err := kgo.NewClient(opts...)
	if err != nil {
		return Explain(cfg, err)
	}
	defer client.Close()
	pingCtx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	if err := client.Ping(pingCtx); err != nil {
		return Explain(cfg, err)
	}
	return nil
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
	TotalPartitions  int                `json:"totalPartitions"`
	UnderReplicated  []PartitionHealth  `json:"underReplicated"` // ISR < 副本数，仍有 leader
	Offline          []PartitionHealth  `json:"offline"`         // 没有 leader，不可读写
	IsrShrunk        []PartitionHealth  `json:"isrShrunk"`       // ISR 少了副本（含 offline）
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
				Broker:    int32(node),
				Key:       c.Key,
				Value:     v,
				Source:    src,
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

// Close 关闭所有客户端。
func (m *Manager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]cached{}
	m.mu.Unlock()
	for _, c := range clients {
		c.client.Close()
	}
}