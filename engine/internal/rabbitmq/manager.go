// Package rabbitmq 通过官方 Management HTTP API 提供交换机/队列/绑定管理能力。
package rabbitmq

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"omni-console/engine/internal/conn"
)

// Manager RabbitMQ 管理器。
type Manager struct{}

// NewManager 构造 RabbitMQ 管理器。
func NewManager() *Manager {
	return &Manager{}
}

// 管理接口独立超时，避免节点无响应时把整条 HTTP 请求拖住。
var mgmtClient = &http.Client{Timeout: 10 * time.Second}

// mgmtBase 返回 Management API 基地址。
// 连接里填 AMQP 端口（5672/5671）时自动换算到对应的管理端口（15672/15671）。
func mgmtBase(cfg *conn.ConnConfig) string {
	host, port := cfg.Host, cfg.Port
	switch port {
	case 5672:
		port = 15672
	case 5671:
		port = 15671
	}
	return fmt.Sprintf("http://%s:%d/api", host, port)
}

// get 调用 Management API 的 GET 路径，返回原始 body。
func (m *Manager) get(ctx context.Context, cfg *conn.ConnConfig, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mgmtBase(cfg)+"/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(cfg.User, cfg.Password)
	resp, err := mgmtClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rabbitmq: 状态 %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// Overview 返回节点概览。
func (m *Manager) Overview(ctx context.Context, cfg *conn.ConnConfig) (map[string]any, error) {
	body, err := m.get(ctx, cfg, "overview")
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(body, &out)
}

// Exchanges 返回交换机列表。
func (m *Manager) Exchanges(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "exchanges")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Queues 返回队列列表。
func (m *Manager) Queues(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "queues")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Bindings 返回绑定关系。
func (m *Manager) Bindings(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "bindings")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

func (m *Manager) post(ctx context.Context, cfg *conn.ConnConfig, path string, body any) ([]byte, error) {
	buf, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mgmtBase(cfg)+"/"+path, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(cfg.User, cfg.Password)
	req.Header.Set("Content-Type", "application/json")
	resp, err := mgmtClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("rabbitmq: 状态 %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// GetMessages 从队列获取消息（ackmode=ack_requeue_true 即获取后重新入队）。
func (m *Manager) GetMessages(ctx context.Context, cfg *conn.ConnConfig, vhost, queue string, count int) ([]map[string]any, error) {
	if vhost == "" {
		vhost = "%2F"
	}
	body, err := m.post(ctx, cfg, fmt.Sprintf("queues/%s/%s/get", vhost, queue), map[string]any{
		"count":    count,
		"ackmode":  "ack_requeue_true",
		"encoding": "auto",
	})
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Publish 向交换机发布消息。
func (m *Manager) Publish(ctx context.Context, cfg *conn.ConnConfig, vhost, exchange, routingKey, payload string) error {
	if vhost == "" {
		vhost = "%2F"
	}
	_, err := m.post(ctx, cfg, fmt.Sprintf("exchanges/%s/%s/publish", vhost, exchange), map[string]any{
		"properties":       map[string]any{},
		"routing_key":      routingKey,
		"payload":          payload,
		"payload_encoding": "string",
	})
	return err
}
