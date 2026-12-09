package capability

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"

	"omni-console/engine/internal/conn"
)

type redisCapability struct{}

func (redisCapability) Type() conn.ConnType { return conn.TypeRedis }

func (redisCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	c := redis.NewClient(&redis.Options{
		Addr:     cfg.Address(),
		Username: cfg.User,
		Password: cfg.Password,
		DB:       0,
	})
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.Ping(ctx).Err()
}

func (redisCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterRedis 注册 Redis 连接测试能力。
func RegisterRedis(r *Registry) {
	r.Register(redisCapability{})
}
