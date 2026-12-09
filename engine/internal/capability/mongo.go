package capability

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"omni-console/engine/internal/conn"
)

type mongoCapability struct{}

func (mongoCapability) Type() conn.ConnType { return conn.TypeMongo }

func (mongoCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	uri := fmt.Sprintf("mongodb://%s:%s@%s:%d", cfg.User, cfg.Password, cfg.Host, cfg.Port)
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		return err
	}
	defer client.Disconnect(ctx)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return client.Ping(ctx, nil)
}

func (mongoCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterMongo 注册 MongoDB 连接测试能力。
func RegisterMongo(r *Registry) {
	r.Register(mongoCapability{})
}
