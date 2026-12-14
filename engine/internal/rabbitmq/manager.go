// Package rabbitmq 通过官方 Management HTTP API 提供交换机/队列/绑定管理能力。
package rabbitmq

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/tlsutil"
)

// Manager RabbitMQ 管理器。
// 只走 Management HTTP API，无长连接需要缓存；tunnel 为可选 SSH 隧道函数。
type Manager struct {
	tunnel func(cfg *conn.ConnConfig, target string) (string, error)
}

// NewManager 构造 RabbitMQ 管理器。tunnel 为可选 SSH 隧道函数（可为 nil）。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{tunnel: tunnel}
}

// mgmtClient 明文管理接口共用的 HTTP 客户端。
// 管理接口独立超时，避免节点无响应时把整条 HTTP 请求拖住。
var mgmtClient = &http.Client{Timeout: 10 * time.Second}

// mgmtBase 返回 Management API 基地址。
// 连接里填 AMQP 端口（5672/5671）时自动换算到对应的管理端口（15672/15671）；
// 启用 TLS 时走 https（15671 是 rabbitmq_management 的 TLS 端口）。
func (m *Manager) mgmtBase(cfg *conn.ConnConfig) (string, error) {
	host, port := cfg.Host, cfg.Port
	switch port {
	case 5672:
		port = 15672
	case 5671:
		port = 15671
	}
	if cfg.SSHHost != "" && m.tunnel != nil {
		local, err := m.tunnel(cfg, net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			return "", fmt.Errorf("rabbitmq: SSH 隧道建立失败：%w", err)
		}
		if h, p, e := net.SplitHostPort(local); e == nil {
			host = h
			port, _ = strconv.Atoi(p)
		}
	}
	scheme := "http"
	if tlsutil.Enabled(cfg) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s:%d/api", scheme, host, port), nil
}

// httpClientOf 返回本次请求使用的 HTTP 客户端（TLS 需要带自定义证书校验）。
func (m *Manager) httpClientOf(cfg *conn.ConnConfig) (*http.Client, error) {
	tlsCfg, enabled, err := tlsutil.Config(cfg, cfg.Host)
	if err != nil {
		return nil, fmt.Errorf("rabbitmq: %w", err)
	}
	if !enabled {
		return mgmtClient, nil
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:     tlsCfg,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
		},
	}, nil
}

// get 调用 Management API 的 GET 路径，返回原始 body。
func (m *Manager) get(ctx context.Context, cfg *conn.ConnConfig, path string) ([]byte, error) {
	base, err := m.mgmtBase(cfg)
	if err != nil {
		return nil, err
	}
	client, err := m.httpClientOf(cfg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(cfg.User, cfg.Password)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rabbitmq: 状态 %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// TestConnection 调用管理接口的 overview，供「测试连接」使用。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig, tunnel func(cfg *conn.ConnConfig, target string) (string, error)) error {
	m := NewManager(tunnel)
	_, err := m.get(ctx, cfg, "overview")
	return err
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
	base, err := m.mgmtBase(cfg)
	if err != nil {
		return nil, err
	}
	client, err := m.httpClientOf(cfg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/"+path, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(cfg.User, cfg.Password)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("rabbitmq: 状态 %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// vhostPath 把 vhost 规整成管理 API 的路径段。
// 默认 vhost 是 "/"，在路径里必须写成 %2F；自定义 vhost 也要整体转义，
// 否则「/prod」「a b」这类名字会把 URL 拼坏。
func vhostPath(vhost string) string {
	vhost = strings.TrimSpace(vhost)
	if vhost == "" {
		vhost = "/"
	}
	return url.PathEscape(vhost)
}

// GetMessages 从队列获取消息（ackmode=ack_requeue_true 即获取后重新入队）。
func (m *Manager) GetMessages(ctx context.Context, cfg *conn.ConnConfig, vhost, queue string, count int) ([]map[string]any, error) {
	body, err := m.post(ctx, cfg, fmt.Sprintf("queues/%s/%s/get", vhostPath(vhost), url.PathEscape(queue)), map[string]any{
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
	_, err := m.post(ctx, cfg, fmt.Sprintf("exchanges/%s/%s/publish", vhostPath(vhost), url.PathEscape(exchange)), map[string]any{
		"properties":       map[string]any{},
		"routing_key":      routingKey,
		"payload":          payload,
		"payload_encoding": "string",
	})
	return err
}
