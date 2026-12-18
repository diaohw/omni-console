// Package mqtt 通过 EMQX 自带的 REST v5 API 提供客户端 / 订阅 / 主题管理与消息发布。
// 不持有长连接：每次请求按配置组装 HTTP 调用，tunnel 为可选 SSH 隧道函数。
// 认证：POST /api/v5/login 换取 JWT，后续请求用 Authorization: Bearer <token>。
package mqtt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"omni-console/engine/internal/batchjob"
	"omni-console/engine/internal/conn"
)

// Manager EMQX 管理器。
type Manager struct {
	tunnel func(cfg *conn.ConnConfig, target string) (string, error)
	jobs   *batchjob.Manager
}

// NewManager 构造 MQTT 管理器。tunnel 为可选 SSH 隧道函数（可为 nil）。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{tunnel: tunnel, jobs: batchjob.NewManager()}
}

// 管理接口独立超时，避免节点无响应时把整条 HTTP 请求拖住。
var httpClient = &http.Client{Timeout: 10 * time.Second}

// base 返回 EMQX REST v5 基地址。连接里填 REST 端口（默认 18083）；
// 走 SSH 隧道时先把目标转发到本地端口再回代。
func (m *Manager) base(cfg *conn.ConnConfig) (string, error) {
	host, port := cfg.Host, cfg.Port
	if port == 0 {
		port = 18083
	}
	if cfg.SSHHost != "" && m.tunnel != nil {
		local, err := m.tunnel(cfg, net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			return "", fmt.Errorf("mqtt: SSH 隧道建立失败：%w", err)
		}
		if h, p, e := net.SplitHostPort(local); e == nil {
			host = h
			port, _ = strconv.Atoi(p)
		}
	}
	return fmt.Sprintf("http://%s:%d/api/v5", host, port), nil
}

// credentials 规整账号：EMQX 默认管理员 admin/public，留空时回代。
func credentials(cfg *conn.ConnConfig) (string, string) {
	user := cfg.User
	if user == "" {
		user = "admin"
	}
	pass := cfg.Password
	if pass == "" {
		pass = "public"
	}
	return user, pass
}

// login 调登录接口换取 JWT。
func login(ctx context.Context, base, user, pass string) (string, error) {
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("mqtt: 登录状态 %d", resp.StatusCode)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", fmt.Errorf("mqtt: 登录未返回 token")
	}
	return out.Token, nil
}

// envelope EMQX 列表响应统一为 {"data": [...], "meta": {...}}。
type envelope struct {
	Data []map[string]any `json:"data"`
}

func (m *Manager) do(ctx context.Context, cfg *conn.ConnConfig, method, base, path string, body any) ([]byte, error) {
	user, pass := credentials(cfg)
	token, err := login(ctx, base, user, pass)
	if err != nil {
		return nil, err
	}

	var reader io.Reader
	if body != nil {
		buf, _ := json.Marshal(body)
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/"+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mqtt: 状态 %d", resp.StatusCode)
	}
	return data, nil
}

// TestConnection 调 nodes 节点信息，供「测试连接」使用。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig, tunnel func(cfg *conn.ConnConfig, target string) (string, error)) error {
	m := NewManager(tunnel)
	base, err := m.base(cfg)
	if err != nil {
		return err
	}
	_, err = m.do(ctx, cfg, http.MethodGet, base, "nodes", nil)
	return err
}

// list 解析信封里的 data 数组。
func (m *Manager) list(ctx context.Context, cfg *conn.ConnConfig, path string) ([]map[string]any, error) {
	base, err := m.base(cfg)
	if err != nil {
		return nil, err
	}
	body, err := m.do(ctx, cfg, http.MethodGet, base, path, nil)
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, err
	}
	return env.Data, nil
}

// Clients 返回在线客户端列表。
func (m *Manager) Clients(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	return m.list(ctx, cfg, "clients")
}

// Subscriptions 返回订阅关系列表。
func (m *Manager) Subscriptions(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	return m.list(ctx, cfg, "subscriptions")
}

// Topics 返回主题列表（含保留消息数等统计）。
func (m *Manager) Topics(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	return m.list(ctx, cfg, "topics")
}

// Publish 向指定主题发布一条消息。qos 取 0/1/2，retain 表示是否作为保留消息。
func (m *Manager) Publish(ctx context.Context, cfg *conn.ConnConfig, topic, payload string, qos int, retain bool) error {
	base, err := m.base(cfg)
	if err != nil {
		return err
	}
	if qos < 0 || qos > 2 {
		qos = 0
	}
	_, err = m.do(ctx, cfg, http.MethodPost, base, "publish", map[string]any{
		"topic":   topic,
		"payload": payload,
		"qos":     qos,
		"retain":  retain,
	})
	return err
}

// BatchRequest 批量投递请求。
type BatchRequest struct {
	Topic   string `json:"topic"`
	Payload string `json:"payload"`
	QoS     int    `json:"qos"`
	Retain  bool   `json:"retain"`
	Count   int    `json:"count"`
	Rate    int    `json:"rate"`
}

// StartBatch 启动一个后台批量投递任务，立即返回任务快照。
func (m *Manager) StartBatch(cfg *conn.ConnConfig, req BatchRequest) (*batchjob.Job, error) {
	return m.jobs.Start(cfg, "mqtt", batchjob.StartRequest{
		Targets: []string{req.Topic},
		Count:   req.Count,
		Rate:    req.Rate,
		Pub: func(ctx context.Context, seq int64, target string) error {
			body := batchjob.Expand(req.Payload, seq, target)
			return m.Publish(ctx, cfg, req.Topic, body, req.QoS, req.Retain)
		},
	})
}

// BatchOf 取批量任务快照。
func (m *Manager) BatchOf(jobID string) (*batchjob.Job, error) { return m.jobs.Of(jobID) }

// CancelBatch 取消批量任务。
func (m *Manager) CancelBatch(jobID string) error { return m.jobs.Cancel(jobID) }

// WatchBatch 订阅批量任务进度快照。
func (m *Manager) WatchBatch(jobID string) (*batchjob.Job, <-chan *batchjob.Job, func()) {
	return m.jobs.Watch(jobID)
}
