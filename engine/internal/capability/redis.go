package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	redisx "omni-console/engine/internal/redis"
)

type redisCapability struct{}

func (redisCapability) Type() conn.ConnType { return conn.TypeRedis }

func (redisCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	// 与管理端复用同一套参数组装（SSH 隧道 + TLS），
	// 否则会出现「测试通过、进工作台却连不上」的假绿灯。
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return redisx.TestConnection(ctx, cfg)
}

func (redisCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterRedis 注册 Redis 连接测试能力。
func RegisterRedis(r *Registry) {
	r.Register(redisCapability{})
}