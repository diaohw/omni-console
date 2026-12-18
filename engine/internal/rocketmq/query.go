package rocketmq

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	primitive "github.com/apache/rocketmq-client-go/v2/primitive"

	"omni-console/engine/internal/conn"
)

// 只读浏览使用的虚拟消费组：Pull 不提交位点，这里仅满足协议头要求。
const browseConsumerGroup = "omni-console-browser"

// MessageQuery 只读消息查询条件。
type MessageQuery struct {
	Group    string
	Topic    string
	Key      string
	MsgId    string
	Tag      string
	BeginMs  int64
	EndMs    int64
	QueueId  int32
	Offset   int64
	Limit    int
	Order    string // asc / desc
}

// MessageRow 统一消息记录，供前端列表与详情展示。
type MessageRow struct {
	MessageId        string            `json:"messageId"`
	OffsetMsgId      string            `json:"offsetMsgId"`
	Topic            string            `json:"topic"`
	Tag              string            `json:"tag"`
	Keys             []string          `json:"keys"`
	Properties       map[string]string `json:"properties"`
	Body             string            `json:"body"`
	BornTimestamp    string            `json:"bornTimestamp"`
	StoreTimestamp   string            `json:"storeTimestamp"`
	QueueId          int32             `json:"queueId"`
	QueueOffset      int64             `json:"queueOffset"`
	CommitLogOffset  int64             `json:"commitLogOffset"`
	BrokerName       string            `json:"brokerName"`
	ReconsumeTimes   int32             `json:"reconsumeTimes"`
	BornHost         string            `json:"bornHost"`
	StoreHost        string            `json:"storeHost"`
	Size             int               `json:"size"`
	DelayTimeLevel   string            `json:"delayTimeLevel"`
	ProducerGroup    string            `json:"producerGroup"`
}

// TraceStage 轨迹阶段。
type TraceStage struct {
	Stage    string `json:"stage"` // produce / store / consume
	Group    string `json:"group,omitempty"`
	ClientId string `json:"clientId,omitempty"`
	ClientAddr string `json:"clientAddr,omitempty"`
	Event    string `json:"event"`
	Detail   string `json:"detail,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

// DLQTopic 返回消费组对应的死信主题名。
func DLQTopic(group string) string {
	return "%DLQ%" + group
}

// QueryMessages 只读查询 Broker 存储中的消息：支持 Topic+时间范围、队列/位点、Key/Tag 内存过滤。
// 该方法不 Ack、不提交消费位点。
func (m *Manager) QueryMessages(ctx context.Context, cfg *conn.ConnConfig, q MessageQuery) ([]MessageRow, error) {
	if q.Topic == "" && q.MsgId == "" {
		return nil, fmt.Errorf("topic 或 messageId 不能为空")
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	if q.Limit > 200 {
		q.Limit = 200
	}

	addr := brokerAddr(cfg)

	// 1. 按 OffsetMsgId 精确定位：解析出 Broker 地址与 CommitLogOffset，直接 View。
	if strings.TrimSpace(q.MsgId) != "" {
		return m.viewByMsgID(ctx, addr, q)
	}

	cli, err := newAdminClient(cfg)
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	queues, err := cli.FetchPublishMessageQueues(ctx, q.Topic)
	if err != nil {
		return nil, err
	}

	// 指定队列时只查该队列。不复用 queues 底层数组，避免边遍历边 append 互相覆盖。
	filtered := make([]*primitive.MessageQueue, 0, len(queues))
	for _, mq := range queues {
		if q.QueueId < 0 || int32(mq.QueueId) == q.QueueId {
			filtered = append(filtered, mq)
		}
	}

	// Broker 校验 Pull 请求的消费组必须已在组注册信息里存在，不能临时造一个组。
	// 优先用前端传入组，其次连接配置默认组，最后才回退内置组。
	pullGroup := strings.TrimSpace(q.Group)
	if pullGroup == "" {
		pullGroup = strings.TrimSpace(cfg.Database)
	}
	if pullGroup == "" {
		pullGroup = browseConsumerGroup
	}

	// Pull 请求头已置 subscription 位（见 pull），Broker 使用请求头自带订阅表达式，
	// 不再校验在线消费者内存表，因此无需再通过心跳注册临时消费组。
	rows := make([]MessageRow, 0, q.Limit)
	perQueue := q.Limit
	var errs []error
	for _, mq := range filtered {
		from, err := m.searchOffset(ctx, addr, q.Topic, int32(mq.QueueId), q.BeginMs)
		if err != nil {
			log.Printf("[rmq-query] queue=%d searchOffset err=%v", mq.QueueId, err)
			errs = append(errs, fmt.Errorf("queue %d 搜索位点: %w", mq.QueueId, err))
			continue
		}
		if q.Offset > 0 {
			from = q.Offset
		}
		end, err := m.maxOffset(ctx, addr, q.Topic, int32(mq.QueueId))
		if err != nil {
			log.Printf("[rmq-query] queue=%d maxOffset err=%v", mq.QueueId, err)
			errs = append(errs, fmt.Errorf("queue %d 最大位点: %w", mq.QueueId, err))
			continue
		}
		if q.EndMs > 0 {
			if endByTime, err := m.searchOffset(ctx, addr, q.Topic, int32(mq.QueueId), q.EndMs); err == nil {
				end = endByTime
			}
		}
		if end <= from {
			continue
		}
		batch := int32(perQueue)
		if batch > 32 {
			batch = 32
		}
		if remain := end - from; remain < int64(batch) {
			batch = int32(remain)
		}
		msgs, next, err := m.pull(ctx, addr, q.Topic, pullGroup, int32(mq.QueueId), from, batch)
		log.Printf("[rmq-query] topic=%s queue=%d from=%d end=%d next=%d msgs=%d err=%v",
			q.Topic, mq.QueueId, from, end, next, len(msgs), err)
		if err != nil {
			errs = append(errs, fmt.Errorf("queue %d 拉取消息: %w", mq.QueueId, err))
			continue
		}
		for _, ext := range msgs {
			row := messageExtToRow(ext, mq.BrokerName)
			if !matchQuery(row, q) {
				continue
			}
			rows = append(rows, row)
		}
		_ = next
	}

	if len(rows) == 0 && len(errs) > 0 {
		return nil, errs[0]
	}

	sortRows(rows, q.Order)
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	return rows, nil
}

// viewByMsgID 按 OffsetMsgId 解析 Broker 地址与物理位点并查看单条消息。
func (m *Manager) viewByMsgID(ctx context.Context, addr string, q MessageQuery) ([]MessageRow, error) {
	id := strings.ToUpper(strings.TrimSpace(q.MsgId))
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) < 16 {
		return nil, fmt.Errorf("messageId 格式非法，应为 32 位十六进制 OffsetMsgId")
	}
	port := int(binary.BigEndian.Uint32(raw[4:8]))
	commitOffset := int64(binary.BigEndian.Uint64(raw[8:16]))
	// MsgId 内嵌的 Broker 地址优先；主题/队列仍用查询条件，缺失时由 Broker 按位点容错。
	if ip := net.IP(raw[0:4]).String(); ip != "0.0.0.0" {
		addr = net.JoinHostPort(ip, strconv.Itoa(port))
	}

	ext := map[string]string{
		"topic":   q.Topic,
		"queueId": strconv.FormatInt(int64(q.QueueId), 10),
		"offset":  strconv.FormatInt(commitOffset, 10),
	}
	resp, err := remotingInvoke(ctx, addr, cmdViewMessageByID, ext, nil)
	if err != nil {
		return nil, err
	}
	extMsgs := primitive.DecodeMessage(resp.Body)
	rows := make([]MessageRow, 0, len(extMsgs))
	for _, msg := range extMsgs {
		rows = append(rows, messageExtToRow(msg, ""))
	}
	return rows, nil
}

// searchOffset 按时间戳搜索队列起始位点。
func (m *Manager) searchOffset(ctx context.Context, addr, topic string, queueId int32, tsMs int64) (int64, error) {
	if tsMs <= 0 {
		return 0, nil
	}
	resp, err := remotingInvoke(ctx, addr, cmdSearchOffsetByTimestamp, map[string]string{
		"topic":     topic,
		"queueId":   strconv.FormatInt(int64(queueId), 10),
		"timestamp": strconv.FormatInt(tsMs, 10),
	}, nil)
	if err != nil {
		return 0, err
	}
	return offsetFromExt(resp), nil
}

// maxOffset 查询队列最大位点。
func (m *Manager) maxOffset(ctx context.Context, addr, topic string, queueId int32) (int64, error) {
	resp, err := remotingInvoke(ctx, addr, cmdGetMaxOffset, map[string]string{
		"topic":   topic,
		"queueId": strconv.FormatInt(int64(queueId), 10),
	}, nil)
	if err != nil {
		return 0, err
	}
	return offsetFromExt(resp), nil
}

// pull 从指定队列位点拉取一批消息，返回消息列表与下一批起始位点。
func (m *Manager) pull(ctx context.Context, addr, topic, group string, queueId int32, from int64, maxNum int32) ([]*primitive.MessageExt, int64, error) {
	// sysFlag 位定义（对齐 SDK buildSysFlag）：
	// bit0 commitOffset 提交位点（浏览关闭=0），bit1 suspend 长轮询（0），
	// bit2 subscription 请求头自带订阅表达式（1），bit3 classFilter（0）。
	// 置上 subscription 位后，Broker 使用请求头里的订阅，不再查在线消费者内存表，
	// 否则会返回 24 the consumer's group info not exist。
	ext := map[string]string{
		"consumerGroup":        group,
		"topic":                topic,
		"queueId":              strconv.FormatInt(int64(queueId), 10),
		"queueOffset":          strconv.FormatInt(from, 10),
		"maxMsgNums":           strconv.FormatInt(int64(maxNum), 10),
		"sysFlag":              "4",
		"commitOffset":        "-1",
		"suspendTimeoutMillis": "0",
		"subscription":         "*",
		"subVersion":           "0",
		"expressionType":       "TAG",
	}
	resp, err := remotingInvoke(ctx, addr, cmdPullMessage, ext, nil)
	if err != nil {
		return nil, 0, err
	}
	next, _ := strconv.ParseInt(resp.ExtFields["nextBeginOffset"], 10, 64)
	maxOff, _ := strconv.ParseInt(resp.ExtFields["maxOffset"], 10, 64)
	log.Printf("[rmq-pull] queue=%d code=%d remark=%q bodyLen=%d next=%d maxOffset=%d",
		queueId, resp.Code, resp.Remark, len(resp.Body), next, maxOff)
	return primitive.DecodeMessage(resp.Body), next, nil
}

// matchQuery 做 Key/Tag/时间范围内存过滤。
func matchQuery(row MessageRow, q MessageQuery) bool {
	if q.Tag != "" && !strings.EqualFold(row.Tag, q.Tag) {
		return false
	}
	if q.Key != "" {
		hit := false
		for _, k := range row.Keys {
			if strings.Contains(strings.ToLower(k), strings.ToLower(q.Key)) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	if q.BeginMs > 0 || q.EndMs > 0 {
		ts := parseRowTs(row.BornTimestamp)
		if q.BeginMs > 0 && ts < q.BeginMs {
			return false
		}
		if q.EndMs > 0 && ts > q.EndMs {
			return false
		}
	}
	return true
}

func messageExtToRow(ext *primitive.MessageExt, brokerName string) MessageRow {
	if ext == nil {
		return MessageRow{}
	}
	keys := strings.Fields(ext.GetKeys())
	props := ext.GetProperties()
	body := string(ext.Body)

	row := MessageRow{
		MessageId:       ext.MsgId,
		OffsetMsgId:     ext.OffsetMsgId,
		Topic:           ext.Topic,
		Tag:             ext.GetTags(),
		Keys:            keys,
		Properties:      props,
		Body:            body,
		QueueId:         int32(ext.Queue.QueueId),
		QueueOffset:     ext.QueueOffset,
		CommitLogOffset: ext.CommitLogOffset,
		BrokerName:      brokerName,
		ReconsumeTimes:  ext.ReconsumeTimes,
		BornHost:        ext.BornHost,
		StoreHost:       ext.StoreHost,
		Size:            len(ext.Body),
		DelayTimeLevel:  ext.GetProperty(primitive.PropertyDelayTimeLevel),
		ProducerGroup:   ext.GetProperty(primitive.PropertyProducerGroup),
	}
	if ext.BornTimestamp > 0 {
		row.BornTimestamp = time.UnixMilli(ext.BornTimestamp).Format(time.RFC3339)
	}
	if ext.StoreTimestamp > 0 {
		row.StoreTimestamp = time.UnixMilli(ext.StoreTimestamp).Format(time.RFC3339)
	}
	return row
}

func parseRowTs(iso string) int64 {
	if iso == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

func sortRows(rows []MessageRow, order string) {
	sort.SliceStable(rows, func(i, j int) bool {
		ti, tj := parseRowTs(rows[i].BornTimestamp), parseRowTs(rows[j].BornTimestamp)
		if ti == tj {
			return rows[i].QueueOffset < rows[j].QueueOffset
		}
		if order == "desc" {
			return ti > tj
		}
		return ti < tj
	})
}

// QueryDLQMessages 查询指定消费组的死信主题消息。
func (m *Manager) QueryDLQMessages(ctx context.Context, cfg *conn.ConnConfig, group string, limit int) ([]MessageRow, error) {
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, fmt.Errorf("消费组不能为空")
	}
	return m.QueryMessages(ctx, cfg, MessageQuery{
		Topic: DLQTopic(group),
		Limit: limit,
		Order: "desc",
	})
}

// MessageTrace 生成消息轨迹快照。未开启 Broker 消息轨迹时，这里基于在线成员与堆积位点给出消费状态；
// 详细的投递/重试/异常轨迹需要集群开启 Trace 并读取 Trace Topic 后再补全。
func (m *Manager) MessageTrace(ctx context.Context, cfg *conn.ConnConfig, group, topic, msgId string) ([]TraceStage, error) {
	stages := make([]TraceStage, 0, 4)
	stages = append(stages, TraceStage{
		Stage:  "produce",
		Event:  "消息已落盘",
		Detail: "生产与存储信息来自消息属性；完整生产轨迹需开启消息轨迹。",
	})
	if msgId != "" {
		stages[0].Detail = "MessageId: " + msgId
	}
	if strings.TrimSpace(group) == "" {
		stages = append(stages, TraceStage{
			Stage:  "consume",
			Event:  "未指定消费组",
			Detail: "选择消费组后可查看在线成员与堆积位点。",
		})
		return stages, nil
	}

	members, err := m.Members(ctx, cfg, group)
	if err != nil {
		stages = append(stages, TraceStage{Stage: "consume", Group: group, Event: "成员查询失败", Detail: err.Error()})
		return stages, nil
	}
	if len(members) == 0 {
		stages = append(stages, TraceStage{Stage: "consume", Group: group, Event: "无在线消费者", Detail: "该消费组当前没有在线成员。"})
		return stages, nil
	}
	for _, mem := range members {
		stages = append(stages, TraceStage{
			Stage:      "consume",
			Group:      group,
			ClientId:   mem.ClientId,
			ClientAddr: mem.ClientAddr,
			Event:      "在线消费者",
			Detail:     fmt.Sprintf("语言 %s，版本 %d", mem.Language, mem.Version),
		})
	}
	if topic != "" {
		stats, err := m.ConsumeStats(ctx, cfg, group, topic)
		if err == nil {
			for _, s := range stats {
				stages = append(stages, TraceStage{
					Stage:  "consume",
					Group:  group,
					Event:  "队列位点",
					Detail: fmt.Sprintf("Broker %s，队列 %d：已消费 %d，最新 %d，堆积 %d", s.BrokerName, s.QueueId, s.Consumed, s.BrokerEnd, s.Lag),
				})
			}
		}
	}
	return stages, nil
}

