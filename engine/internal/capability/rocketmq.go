package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	rmqx "omni-console/engine/internal/rocketmq"
)

type rocketmqCapability struct{}

func (rocketmqCapability) Type() conn.ConnType { return conn.TypeRocketMQ }

func (rocketmqCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return rmqx.TestConnection(ctx, cfg, testTunnel)
}

func (rocketmqCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterRocketMQ 注册 RocketMQ 连接测试能力。
func RegisterRocketMQ(r *Registry) {
	r.Register(rocketmqCapability{})
}
