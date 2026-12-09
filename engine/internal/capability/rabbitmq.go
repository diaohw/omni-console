package capability

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"omni-console/engine/internal/conn"
)

type rabbitmqCapability struct{}

func (rabbitmqCapability) Type() conn.ConnType { return conn.TypeRabbitMQ }

func (rabbitmqCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	url := fmt.Sprintf("http://%s/api/overview", cfg.Address())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(cfg.User, cfg.Password)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("rabbitmq: 状态 %d", resp.StatusCode)
	}
	return nil
}

func (rabbitmqCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterRabbitMQ 注册 RabbitMQ 连接测试能力。
func RegisterRabbitMQ(r *Registry) {
	r.Register(rabbitmqCapability{})
}
