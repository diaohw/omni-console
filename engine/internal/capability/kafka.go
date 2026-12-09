package capability

import (
	"context"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"omni-console/engine/internal/conn"
)

type kafkaCapability struct{}

func (kafkaCapability) Type() conn.ConnType { return conn.TypeKafka }

func (kafkaCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	client, err := kgo.NewClient(kgo.SeedBrokers(cfg.Address()))
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return client.Ping(ctx)
}

func (kafkaCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterKafka 注册 Kafka 连接测试能力。
func RegisterKafka(r *Registry) {
	r.Register(kafkaCapability{})
}
