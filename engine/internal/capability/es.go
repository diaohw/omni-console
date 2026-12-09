package capability

import (
	"context"
	"fmt"
	"time"

	"github.com/elastic/go-elasticsearch/v8"

	"omni-console/engine/internal/conn"
)

type esCapability struct{}

func (esCapability) Type() conn.ConnType { return conn.TypeES }

func (esCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{fmt.Sprintf("http://%s:%d", cfg.Host, cfg.Port)},
		Username:  cfg.User,
		Password:  cfg.Password,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := client.Info(client.Info.WithContext(ctx))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() {
		return fmt.Errorf("es: 响应状态 %s", res.Status())
	}
	return nil
}

func (esCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterES 注册 Elasticsearch 连接测试能力。
func RegisterES(r *Registry) {
	r.Register(esCapability{})
}
