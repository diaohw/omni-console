package capability

import (
	"context"

	"omni-console/engine/internal/conn"
	kafkax "omni-console/engine/internal/kafka"
)

type kafkaCapability struct{}

func (kafkaCapability) Type() conn.ConnType { return conn.TypeKafka }

// Test 与浏览 topic/group 复用同一套客户端参数（SASL 机制、TLS、超时、SSH 隧道），
// 否则「测试通过但读 topic 超时」这种自相矛盾的情况会一直存在。
func (kafkaCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	return kafkax.TestConnection(ctx, cfg, testTunnel)
}

func (kafkaCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterKafka 注册 Kafka 连接测试能力。
func RegisterKafka(r *Registry) {
	r.Register(kafkaCapability{})
}