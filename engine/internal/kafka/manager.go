// Package kafka 提供 Kafka 元数据浏览与消息查看能力。

package kafka

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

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
	Group        string   `json:"group"`
	State        string   `json:"state"`
	MemberID     string   `json:"memberId"`
	InstanceID   string   `json:"instanceId"`
	ClientID     string   `json:"clientId"`
	ClientHost   string   `json:"clientHost"`
	Topics       []string `json:"topics"`
	Partitions   []string `json:"partitions"` // 形如 "topic-0"，是该成员实际分到的分区
	Protocol     string   `json:"protocol"`   // 分区分配策略，如 range / cooperative-sticky
	ProtocolType string   `json:"protocolType"`
	MemberCount  int      `json:"memberCount"` // 组内成员数；空组为 0
	Coordinator  int32    `json:"coordinator"`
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
			m.touchTunnel(cfg)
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
			m.touchTunnel(cfg)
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

// touchTunnel 在客户端缓存命中时逐个刷新引导节点的 SSH 隧道活跃时间。
func (m *Manager) touchTunnel(cfg *conn.ConnConfig) {
	if cfg.SSHHost != "" && m.tunnel != nil {
		_ = tunnelBrokers(cfg, m.tunnel)
	}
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
