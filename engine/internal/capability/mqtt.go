package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	mqttx "omni-console/engine/internal/mqtt"
)

type mqttCapability struct{}

func (mqttCapability) Type() conn.ConnType { return conn.TypeMQTT }

func (mqttCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return mqttx.TestConnection(ctx, cfg, testTunnel)
}

func (mqttCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterMQTT 注册 MQTT 连接测试能力。
func RegisterMQTT(r *Registry) {
	r.Register(mqttCapability{})
}
