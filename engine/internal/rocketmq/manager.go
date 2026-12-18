// Package rocketmq 提供 RocketMQ 连接管理：v5 proxy gRPC 负责收发，
// v4 admin remoting 负责主题/队列/分组枚举与主题增删。
package rocketmq

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	rmq "github.com/apache/rocketmq-clients/golang/v5"
	cred "github.com/apache/rocketmq-clients/golang/v5/credentials"
	v2 "github.com/apache/rocketmq-clients/golang/v5/protocol/v2"
	adminv4 "github.com/apache/rocketmq-client-go/v2/admin"
	primitive "github.com/apache/rocketmq-client-go/v2/primitive"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"omni-console/engine/internal/batchjob"
	"omni-console/engine/internal/conn"
)

// 本地联调的内嵌 proxy 为 TLS permissive，客户端走明文 h2c 即可。
func init() { rmq.EnableSsl = false }

// Manager RocketMQ 管理器。
type Manager struct {
	tunnel func(cfg *conn.ConnConfig, target string) (string, error)
	jobs   *batchjob.Manager
}

// NewManager 构造 RocketMQ 管理器。tunnel 为可选 SSH 隧道函数（当前 SDK 暂未透传）。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{tunnel: tunnel, jobs: batchjob.NewManager()}
}

// configOf 按连接配置组装 SDK Config：Endpoint 为 5.x 代理（proxy）gRPC 接入点，
// v5 客户端经 proxy 访问 Broker，不直连 NameServer；AK/SK 留空时回代默认值。
func configOf(cfg *conn.ConnConfig) *rmq.Config {
	host, port := cfg.Host, cfg.Port
	if port == 0 {
		port = 8081
	}
	ak, sk := cfg.User, cfg.Password
	if ak == "" {
		ak = "default"
	}
	if sk == "" {
		sk = "default"
	}
	return &rmq.Config{
		Endpoint: net.JoinHostPort(host, strconv.Itoa(port)),
		Credentials: &cred.SessionCredentials{
			AccessKey:    ak,
			AccessSecret: sk,
		},
	}
}

// TestConnection 仅做 gRPC 就绪探测：SDK 的 Producer 需在预置主题路由就绪后才能完成
// settings 同步，而测试连接阶段尚无已知主题，因此这里直接拨号到 proxy gRPC 端口判断可达性。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig, tunnel func(cfg *conn.ConnConfig, target string) (string, error)) error {
	host, port := cfg.Host, cfg.Port
	if port == 0 {
		port = 8081
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	dctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	conn, err := grpc.DialContext(dctx, target, grpc.WithBlock(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	_ = conn.Close()
	return nil
}

// extraPort 从扩展参数取端口，缺省回退默认值。
func extraPort(cfg *conn.ConnConfig, key string, def int) int {
	if cfg.Extra != nil {
		if v, ok := cfg.Extra[key]; ok && v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
	}
	return def
}

// newAdminClient 构造 v4 remoting 管理客户端：namesrv 地址由主机推导，端口可在 Extra 覆盖。
func newAdminClient(cfg *conn.ConnConfig) (adminv4.Admin, error) {
	namesrv := net.JoinHostPort(cfg.Host, strconv.Itoa(extraPort(cfg, "namesrvPort", 9876)))
	return adminv4.NewAdmin(
		adminv4.WithResolver(primitive.NewPassthroughResolver([]string{namesrv})),
	)
}

// 系统内置主题/分组名前缀与固定名，枚举时过滤。
var systemTopicExact = map[string]struct{}{
	"SELF_TEST_TOPIC":   {},
	"BenchmarkTest":     {},
	"OFFSET_MOVED_EVENT": {},
	"TBW102":            {},
	"DefaultCluster":    {},
}

func isSystemTopic(t string) bool {
	switch {
	case strings.HasPrefix(t, "RMQ_SYS_"),
		strings.HasPrefix(t, "rmq_sys_"),
		strings.HasPrefix(t, "SCHEDULE_TOPIC"),
		strings.HasPrefix(t, "DefaultCluster"),
		strings.HasPrefix(t, "broker-"),
		strings.HasSuffix(t, "_REPLY_TOPIC"):
		return true
	}
	_, ok := systemTopicExact[t]
	return ok
}

func isSystemGroup(g string) bool {
	return strings.HasPrefix(g, "CID_") ||
		strings.HasPrefix(g, "TOOLS_") ||
		strings.HasPrefix(g, "SELF_TEST_") ||
		strings.HasPrefix(g, "CID_ONS") ||
		strings.HasPrefix(g, "FILTERSRV_")
}

// Topics 通过 v4 admin 经 namesrv 拉取全部主题，过滤系统内置主题后返回。
func (m *Manager) Topics(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	cli, err := newAdminClient(cfg)
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	tl, err := cli.FetchAllTopicList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(tl.TopicList))
	for _, t := range tl.TopicList {
		if isSystemTopic(t) {
			continue
		}
		out = append(out, map[string]any{"name": t})
	}
	return out, nil
}

// Groups 通过 v4 admin 直连 broker 拉取全部消费组，过滤系统内置组后返回。
// 注意：多 broker 集群下需先取集群 broker 列表再聚合，当前单 broker 用主机:默认 remoting 端口。
func (m *Manager) Groups(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	cli, err := newAdminClient(cfg)
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	brokerAddr := net.JoinHostPort(cfg.Host, strconv.Itoa(extraPort(cfg, "brokerPort", 10911)))
	gw, err := cli.GetAllSubscriptionGroup(ctx, brokerAddr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(gw.SubscriptionGroupTable))
	for k := range gw.SubscriptionGroupTable {
		if isSystemGroup(k) {
			continue
		}
		out = append(out, map[string]any{"name": k})
	}
	return out, nil
}

// CreateTopic 在指定 broker 上新建主题，readQ/writeQ 为读/写队列数，<=0 时取默认 4。
func (m *Manager) CreateTopic(ctx context.Context, cfg *conn.ConnConfig, topic string, readQ, writeQ int) error {
	if readQ <= 0 {
		readQ = 4
	}
	if writeQ <= 0 {
		writeQ = 4
	}
	cli, err := newAdminClient(cfg)
	if err != nil {
		return err
	}
	defer cli.Close()

	brokerAddr := net.JoinHostPort(cfg.Host, strconv.Itoa(extraPort(cfg, "brokerPort", 10911)))
	return cli.CreateTopic(ctx,
		adminv4.WithTopicCreate(topic),
		adminv4.WithBrokerAddrCreate(brokerAddr),
		adminv4.WithReadQueueNums(readQ),
		adminv4.WithWriteQueueNums(writeQ),
		adminv4.WithPerm(6), // 6 = 可读可写
	)
}

// DeleteTopic 删除指定主题（先 broker 后 namesrv）。
func (m *Manager) DeleteTopic(ctx context.Context, cfg *conn.ConnConfig, topic string) error {
	cli, err := newAdminClient(cfg)
	if err != nil {
		return err
	}
	defer cli.Close()

	brokerAddr := net.JoinHostPort(cfg.Host, strconv.Itoa(extraPort(cfg, "brokerPort", 10911)))
	return cli.DeleteTopic(ctx,
		adminv4.WithTopicDelete(topic),
		adminv4.WithBrokerAddrDelete(brokerAddr),
	)
}

// Queues 返回主题的消息队列列表（brokerName / queueId）。
func (m *Manager) Queues(ctx context.Context, cfg *conn.ConnConfig, topic string) ([]map[string]any, error) {
	cli, err := newAdminClient(cfg)
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	mqs, err := cli.FetchPublishMessageQueues(ctx, topic)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(mqs))
	for _, mq := range mqs {
		out = append(out, map[string]any{
			"brokerName": mq.BrokerName,
			"queueId":    mq.QueueId,
		})
	}
	return out, nil
}

// publishOne 临时起一个 Producer 向主题发一条消息，tag 可选。
// 批量任务逐条投递时复用该路径；单条快发也走这里。
func (m *Manager) publishOne(ctx context.Context, cfg *conn.ConnConfig, topic, tag, payload string) error {
	p, err := rmq.NewProducer(configOf(cfg), rmq.WithTopics(topic))
	if err != nil {
		return err
	}
	if err := p.Start(); err != nil {
		return err
	}
	defer p.GracefulStop()

	msg := &rmq.Message{Topic: topic, Body: []byte(payload)}
	if tag != "" {
		msg.SetTag(tag)
	}
	_, err = p.Send(ctx, msg)
	return err
}

// Publish 向指定主题发布 count 条消息，tag 可选；count<=0 时按 1 条处理。
func (m *Manager) Publish(ctx context.Context, cfg *conn.ConnConfig, topic, tag, payload string, count int) (int, error) {
	if count <= 0 {
		count = 1
	}
	sent := 0
	for i := 0; i < count; i++ {
		if err := m.publishOne(ctx, cfg, topic, tag, payload); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

// BatchRequest 批量投递请求。
type BatchRequest struct {
	Topic   string `json:"topic"`
	Tag     string `json:"tag"`
	Payload string `json:"payload"`
	Count   int    `json:"count"`
	Rate    int    `json:"rate"`
}

// StartBatch 启动一个后台批量投递任务，立即返回任务快照。
func (m *Manager) StartBatch(cfg *conn.ConnConfig, req BatchRequest) (*batchjob.Job, error) {
	return m.jobs.Start(cfg, "rocketmq", batchjob.StartRequest{
		Targets: []string{req.Topic},
		Count:   req.Count,
		Rate:    req.Rate,
		Pub: func(ctx context.Context, seq int64, target string) error {
			body := batchjob.Expand(req.Payload, seq, target)
			return m.publishOne(ctx, cfg, req.Topic, req.Tag, body)
		},
	})
}

// BatchOf 取批量任务快照。
func (m *Manager) BatchOf(jobID string) (*batchjob.Job, error) { return m.jobs.Of(jobID) }

// CancelBatch 取消批量任务。
func (m *Manager) CancelBatch(jobID string) error { return m.jobs.Cancel(jobID) }

// WatchBatch 订阅批量任务进度快照。
func (m *Manager) WatchBatch(jobID string) (*batchjob.Job, <-chan *batchjob.Job, func()) {
	return m.jobs.Watch(jobID)
}

// Browse 用简易消费者订阅指定主题并拉取一批新消息。只读浏览不 Ack，避免提交真实消费位点。
// group 为消费组，留空时回退连接配置中的默认组，再用内置默认组；count 为拉取条数。
func (m *Manager) Browse(ctx context.Context, cfg *conn.ConnConfig, group, topic string, count int) ([]map[string]any, error) {
	if count <= 0 {
		count = 10
	}
	if group == "" {
		group = cfg.Database
	}
	if group == "" {
		group = "omni-console-consumer"
	}
	c := configOf(cfg)
	c.ConsumerGroup = group

	sc, err := rmq.NewSimpleConsumer(c,
		rmq.WithSimpleSubscriptionExpressions(
			map[string]*rmq.FilterExpression{topic: rmq.SUB_ALL},
		),
		rmq.WithSimpleAwaitDuration(5*time.Second),
	)
	if err != nil {
		return nil, err
	}
	if err := sc.Start(); err != nil {
		return nil, err
	}
	defer sc.GracefulStop()

	msgs, err := sc.Receive(ctx, int32(count), 15*time.Second)
	if err != nil {
		// 队列无新消息属于正常空结果，回显空列表而不是 500。
		if st, ok := rmq.AsErrRpcStatus(err); ok && st.Code == int32(v2.Code_MESSAGE_NOT_FOUND) {
			return []map[string]any{}, nil
		}
		return nil, err
	}

	out := make([]map[string]any, 0, len(msgs))
	for _, mv := range msgs {
		tag := ""
		if t := mv.GetTag(); t != nil {
			tag = *t
		}
		var bornAt string
		if ts := mv.GetBornTimestamp(); ts != nil {
			bornAt = ts.Format(time.RFC3339)
		}
		out = append(out, map[string]any{
			"messageId":    mv.GetMessageId(),
			"topic":        mv.GetTopic(),
			"tag":          tag,
			"keys":         mv.GetKeys(),
			"properties":   mv.GetProperties(),
			"body":         string(mv.GetBody()),
			"bornTimestamp": bornAt,
			"attempt":      mv.GetDeliveryAttempt(),
			"offset":       mv.GetOffset(),
		})
	}
	return out, nil
}
