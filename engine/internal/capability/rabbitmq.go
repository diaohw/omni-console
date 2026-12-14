package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	mqx "omni-console/engine/internal/rabbitmq"
)

type rabbitmqCapability struct{}

func (rabbitmqCapability) Type() conn.ConnType { return conn.TypeRabbitMQ }

func (rabbitmqCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	// 复用工作台的管理接口解析（AMQP 端口 → 管理端口、https、SSH 隧道）
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return mqx.TestConnection(ctx, cfg, testTunnel)
}

func (rabbitmqCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterRabbitMQ 注册 RabbitMQ 连接测试能力。
func RegisterRabbitMQ(r *Registry) {
	r.Register(rabbitmqCapability{})
}