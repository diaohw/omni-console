package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	mongox "omni-console/engine/internal/mongo"
)

type mongoCapability struct{}

func (mongoCapability) Type() conn.ConnType { return conn.TypeMongo }

func (mongoCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	// 与工作台走同一套参数组装（凭据转义 + TLS），避免测试通过但进不去
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return mongox.TestConnection(ctx, cfg)
}

func (mongoCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterMongo 注册 MongoDB 连接测试能力。
func RegisterMongo(r *Registry) {
	r.Register(mongoCapability{})
}