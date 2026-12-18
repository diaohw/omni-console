package rocketmq

import (
	"context"
	"encoding/json"
	"net"
	"strconv"

	"omni-console/engine/internal/conn"
)

// QueueStat 单条队列的消费位点与堆积情况。
type QueueStat struct {
	BrokerName string `json:"brokerName"`
	QueueId    int32  `json:"queueId"`
	Consumed   int64  `json:"consumed"` // 已提交消费位点；无位点时为 -1
	BrokerEnd  int64  `json:"brokerEnd"` // 队列最新消息位点
	Lag        int64  `json:"lag"`       // 堆积条数
}

// Member 消费组在线成员。
type Member struct {
	ClientId  string `json:"clientId"`
	ClientAddr string `json:"clientAddr"`
	Language  string `json:"language"`
	Version   int32  `json:"version"`
}

// brokerAddr 推导单 broker 的 remoting 地址（主机:brokerPort，缺省 10911）。
func brokerAddr(cfg *conn.ConnConfig) string {
	return net.JoinHostPort(cfg.Host, strconv.Itoa(extraPort(cfg, "brokerPort", 10911)))
}

// ConsumeStats 汇总指定消费组在某主题下各队列的消费位点与堆积 lag。
// 消费位点来自 QueryConsumerOffset(14)；最新位点来自 GetMaxOffset(30)；lag = 最新位点 - 已提交位点。
func (m *Manager) ConsumeStats(ctx context.Context, cfg *conn.ConnConfig, group, topic string) ([]QueueStat, error) {
	queues, err := m.Queues(ctx, cfg, topic)
	if err != nil {
		return nil, err
	}
	addr := brokerAddr(cfg)

	out := make([]QueueStat, 0, len(queues))
	for _, q := range queues {
		brokerName, _ := q["brokerName"].(string)
		queueId, _ := q["queueId"].(int)
		qid := strconv.Itoa(queueId)

		consumed := int64(-1)
		resp, err := remotingInvoke(ctx, addr, cmdQueryConsumerOffset, map[string]string{
			"consumerGroup": group,
			"topic":         topic,
			"queueId":       qid,
		}, nil)
		if err == nil {
			consumed = offsetFromExt(resp)
		}

		brokerEnd := int64(0)
		maxResp, err := remotingInvoke(ctx, addr, cmdGetMaxOffset, map[string]string{
			"topic":   topic,
			"queueId": qid,
		}, nil)
		if err == nil {
			brokerEnd = offsetFromExt(maxResp)
			if brokerEnd < 0 {
				brokerEnd = 0
			}
		}

		lag := int64(0)
		if consumed >= 0 && brokerEnd > consumed {
			lag = brokerEnd - consumed
		}
		out = append(out, QueueStat{
			BrokerName: brokerName,
			QueueId:    int32(queueId),
			Consumed:   consumed,
			BrokerEnd:  brokerEnd,
			Lag:        lag,
		})
	}
	return out, nil
}

// ResetOffset 将指定消费组在某队列上的消费位点重置为 offset（UpdateConsumerOffset 15）。
func (m *Manager) ResetOffset(ctx context.Context, cfg *conn.ConnConfig, group, topic string, queueId int32, offset int64) error {
	addr := brokerAddr(cfg)
	_, err := remotingInvoke(ctx, addr, cmdUpdateConsumerOffset, map[string]string{
		"consumerGroup": group,
		"topic":         topic,
		"queueId":       strconv.Itoa(int(queueId)),
		"commitOffset":  strconv.FormatInt(offset, 10),
	}, nil)
	return err
}

// Members 拉取指定消费组的在线成员（GetConsumerListByGroup 38）。
func (m *Manager) Members(ctx context.Context, cfg *conn.ConnConfig, group string) ([]Member, error) {
	addr := brokerAddr(cfg)
	resp, err := remotingInvoke(ctx, addr, cmdGetConsumerList, map[string]string{
		"consumerGroup": group,
	}, nil)
	if err != nil {
		return nil, err
	}

	var body struct {
		ConnectionSet []Member `json:"connectionSet"`
	}
	if len(resp.Body) > 0 {
		if err := json.Unmarshal(resp.Body, &body); err != nil {
			return nil, err
		}
	}
	return body.ConnectionSet, nil
}
