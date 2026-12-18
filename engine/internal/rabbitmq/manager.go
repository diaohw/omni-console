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

	"omni-console/engine/internal/batchjob"
	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/tlsutil"
)

// Manager RabbitMQ 管理器。
// 只走 Management HTTP API，无长连接需要缓存；tunnel 为可选 SSH 隧道函数。
type Manager struct {
	tunnel func(cfg *conn.ConnConfig, target string) (string, error)
	jobs   *batchjob.Manager
}

// NewManager 构造 RabbitMQ 管理器。tunnel 为可选 SSH 隧道函数（可为 nil）。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{tunnel: tunnel, jobs: batchjob.NewManager()}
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

// do 是 Management API 的通用请求入口。path 为 /api 之后的相对路径，
// body 非 nil 时按 JSON 序列化发送；okCodes 列出允许的成功状态码。
func (m *Manager) do(ctx context.Context, method string, cfg *conn.ConnConfig, path string, body any, okCodes ...int) ([]byte, error) {
	base, err := m.mgmtBase(cfg)
	if err != nil {
		return nil, err
	}
	client, err := m.httpClientOf(cfg)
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
	req.SetBasicAuth(cfg.User, cfg.Password)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	allowed := map[int]bool{http.StatusOK: true, http.StatusCreated: true, http.StatusNoContent: true}
	for _, c := range okCodes {
		allowed[c] = true
	}
	if !allowed[resp.StatusCode] {
		// 读取错误体，便于前端展示 RabbitMQ 返回的具体原因（如 409 冲突、404 不存在）。
		detail, _ := io.ReadAll(resp.Body)
		msg := fmt.Sprintf("rabbitmq: 状态 %d", resp.StatusCode)
		if len(detail) > 0 {
			msg += "：" + strings.TrimSpace(string(detail))
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return io.ReadAll(resp.Body)
}

// get 调用 Management API 的 GET 路径，返回原始 body。
func (m *Manager) get(ctx context.Context, cfg *conn.ConnConfig, path string) ([]byte, error) {
	return m.do(ctx, http.MethodGet, cfg, path, nil)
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

// Connections 返回当前打开的 AMQP 连接。
func (m *Manager) Connections(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "connections")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Channels 返回当前打开的通道。
func (m *Manager) Channels(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "channels")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Vhosts 返回虚拟主机列表。
func (m *Manager) Vhosts(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "vhosts")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

func (m *Manager) post(ctx context.Context, cfg *conn.ConnConfig, path string, body any) ([]byte, error) {
	return m.do(ctx, http.MethodPost, cfg, path, body)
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

// GetMessages 从队列获取消息。
// ackmode 取 ack_requeue_true（预览后回队，默认）或 ack_requeue_false（取出即删除）。
func (m *Manager) GetMessages(ctx context.Context, cfg *conn.ConnConfig, vhost, queue, ackmode string, count int) ([]map[string]any, error) {
	if strings.TrimSpace(ackmode) == "" {
		ackmode = "ack_requeue_true"
	}
	body, err := m.post(ctx, cfg, fmt.Sprintf("queues/%s/%s/get", vhostPath(vhost), url.PathEscape(queue)), map[string]any{
		"count":    count,
		"ackmode":  ackmode,
		"encoding": "auto",
	})
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Publish 向交换机发布消息。properties 携带 headers 等 AMQP 消息属性。
func (m *Manager) Publish(ctx context.Context, cfg *conn.ConnConfig, vhost, exchange, routingKey, payload string, properties map[string]any) error {
	if properties == nil {
		properties = map[string]any{}
	}
	_, err := m.post(ctx, cfg, fmt.Sprintf("exchanges/%s/%s/publish", vhostPath(vhost), url.PathEscape(exchange)), map[string]any{
		"properties":       properties,
		"routing_key":      routingKey,
		"payload":          payload,
		"payload_encoding": "string",
	})
	return err
}

// BatchRequest 批量投递请求。
type BatchRequest struct {
	Vhost      string         `json:"vhost"`
	Exchange   string         `json:"exchange"`
	RoutingKey string         `json:"routingKey"`
	Payload    string         `json:"payload"`
	Properties map[string]any `json:"properties"`
	Count      int            `json:"count"`
	Rate       int            `json:"rate"`
}

// StartBatch 启动一个后台批量投递任务，立即返回任务快照。
func (m *Manager) StartBatch(cfg *conn.ConnConfig, req BatchRequest) (*batchjob.Job, error) {
	target := req.Exchange + "/" + req.RoutingKey
	props := req.Properties
	return m.jobs.Start(cfg, "rabbitmq", batchjob.StartRequest{
		Targets: []string{target},
		Count:   req.Count,
		Rate:    req.Rate,
		Pub: func(ctx context.Context, seq int64, targetName string) error {
			payload := batchjob.Expand(req.Payload, seq, targetName)
			expanded := map[string]any{}
			for k, v := range props {
				if s, ok := v.(string); ok {
					expanded[k] = batchjob.Expand(s, seq, targetName)
				} else {
					expanded[k] = v
				}
			}
			return m.Publish(ctx, cfg, req.Vhost, req.Exchange, req.RoutingKey, payload, expanded)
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

// CreateExchange 在 vhost 下声明交换机。
func (m *Manager) CreateExchange(ctx context.Context, cfg *conn.ConnConfig, vhost, name, typ string, durable, autoDelete, internal bool, arguments map[string]any) error {
	if arguments == nil {
		arguments = map[string]any{}
	}
	_, err := m.do(ctx, http.MethodPut, cfg, fmt.Sprintf("exchanges/%s/%s", vhostPath(vhost), url.PathEscape(name)), map[string]any{
		"type":         typ,
		"durable":      durable,
		"auto_delete":  autoDelete,
		"internal":     internal,
		"arguments":    arguments,
	})
	return err
}

// DeleteExchange 删除交换机；ifUnused 为 true 时仅在未被绑定/引用时删除。
func (m *Manager) DeleteExchange(ctx context.Context, cfg *conn.ConnConfig, vhost, name string, ifUnused bool) error {
	q := url.Values{}
	if ifUnused {
		q.Set("if-unused", "true")
	}
	path := fmt.Sprintf("exchanges/%s/%s", vhostPath(vhost), url.PathEscape(name))
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	_, err := m.do(ctx, http.MethodDelete, cfg, path, nil)
	return err
}

// CreateQueue 在 vhost 下声明队列。
func (m *Manager) CreateQueue(ctx context.Context, cfg *conn.ConnConfig, vhost, name string, durable, autoDelete, exclusive bool, arguments map[string]any) error {
	if arguments == nil {
		arguments = map[string]any{}
	}
	_, err := m.do(ctx, http.MethodPut, cfg, fmt.Sprintf("queues/%s/%s", vhostPath(vhost), url.PathEscape(name)), map[string]any{
		"durable":      durable,
		"auto_delete": autoDelete,
		"exclusive":   exclusive,
		"arguments":   arguments,
	})
	return err
}

// DeleteQueue 删除队列；ifEmpty 限制队列无消息，ifUnused 限制无消费者。
func (m *Manager) DeleteQueue(ctx context.Context, cfg *conn.ConnConfig, vhost, name string, ifEmpty, ifUnused bool) error {
	q := url.Values{}
	if ifEmpty {
		q.Set("if-empty", "true")
	}
	if ifUnused {
		q.Set("if-unused", "true")
	}
	path := fmt.Sprintf("queues/%s/%s", vhostPath(vhost), url.PathEscape(name))
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	_, err := m.do(ctx, http.MethodDelete, cfg, path, nil)
	return err
}

// PurgeQueue 清空队列中的消息（保留队列本身）。
func (m *Manager) PurgeQueue(ctx context.Context, cfg *conn.ConnConfig, vhost, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("queues/%s/%s/contents", vhostPath(vhost), url.PathEscape(name)), nil)
	return err
}

// CreateBinding 把交换机 source 绑定到目标（destType 为 q 队列 / e 交换机）。
func (m *Manager) CreateBinding(ctx context.Context, cfg *conn.ConnConfig, vhost, source, destType, destination, routingKey string, arguments map[string]any) error {
	if arguments == nil {
		arguments = map[string]any{}
	}
	_, err := m.post(ctx, cfg,
		fmt.Sprintf("bindings/%s/e/%s/%s/%s", vhostPath(vhost), url.PathEscape(source), destType, url.PathEscape(destination)),
		map[string]any{
			"routing_key": routingKey,
			"arguments":   arguments,
		})
	return err
}

// DeleteBinding 删除绑定，props 为列表返回的 properties_key。
func (m *Manager) DeleteBinding(ctx context.Context, cfg *conn.ConnConfig, vhost, source, destType, destination, props string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg,
		fmt.Sprintf("bindings/%s/e/%s/%s/%s/%s", vhostPath(vhost), url.PathEscape(source), destType, url.PathEscape(destination), url.PathEscape(props)), nil)
	return err
}

// CloseConnection 强制关闭一条连接。
func (m *Manager) CloseConnection(ctx context.Context, cfg *conn.ConnConfig, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("connections/%s", url.PathEscape(name)), nil)
	return err
}

// CloseChannel 强制关闭一条通道。
func (m *Manager) CloseChannel(ctx context.Context, cfg *conn.ConnConfig, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("channels/%s", url.PathEscape(name)), nil)
	return err
}

// ---------- administrator 级管理 ----------

// Users 返回内部用户列表。
func (m *Manager) Users(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "users")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Permissions 返回全集群的用户权限列表。
func (m *Manager) Permissions(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "permissions")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Policies 返回全集群策略列表。
func (m *Manager) Policies(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "policies")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// Parameters 返回 vhost 级运行参数列表。
func (m *Manager) Parameters(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "parameters")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// GlobalParameters 返回全局运行参数列表。
func (m *Manager) GlobalParameters(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "global-parameters")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// UpsertVhost 创建或更新虚拟主机。
func (m *Manager) UpsertVhost(ctx context.Context, cfg *conn.ConnConfig, name string, body map[string]any) error {
	_, err := m.do(ctx, http.MethodPut, cfg, fmt.Sprintf("vhosts/%s", url.PathEscape(name)), body)
	return err
}

// DeleteVhost 删除虚拟主机。
func (m *Manager) DeleteVhost(ctx context.Context, cfg *conn.ConnConfig, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("vhosts/%s", url.PathEscape(name)), nil)
	return err
}

// UpsertUser 创建或更新用户（密码或标签）。
func (m *Manager) UpsertUser(ctx context.Context, cfg *conn.ConnConfig, name string, body map[string]any) error {
	_, err := m.do(ctx, http.MethodPut, cfg, fmt.Sprintf("users/%s", url.PathEscape(name)), body)
	return err
}

// DeleteUser 删除用户。
func (m *Manager) DeleteUser(ctx context.Context, cfg *conn.ConnConfig, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("users/%s", url.PathEscape(name)), nil)
	return err
}

// GrantPermission 授予或更新用户在指定 vhost 的权限。
func (m *Manager) GrantPermission(ctx context.Context, cfg *conn.ConnConfig, vhost, user, configure, write, read string) error {
	_, err := m.do(ctx, http.MethodPut, cfg,
		fmt.Sprintf("permissions/%s/%s", vhostPath(vhost), url.PathEscape(user)),
		map[string]any{"configure": configure, "write": write, "read": read})
	return err
}

// RevokePermission 撤销用户在指定 vhost 的权限。
func (m *Manager) RevokePermission(ctx context.Context, cfg *conn.ConnConfig, vhost, user string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg,
		fmt.Sprintf("permissions/%s/%s", vhostPath(vhost), url.PathEscape(user)), nil)
	return err
}

// UpsertPolicy 创建或更新策略。
func (m *Manager) UpsertPolicy(ctx context.Context, cfg *conn.ConnConfig, vhost, name string, body map[string]any) error {
	_, err := m.do(ctx, http.MethodPut, cfg, fmt.Sprintf("policies/%s/%s", vhostPath(vhost), url.PathEscape(name)), body)
	return err
}

// DeletePolicy 删除策略。
func (m *Manager) DeletePolicy(ctx context.Context, cfg *conn.ConnConfig, vhost, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("policies/%s/%s", vhostPath(vhost), url.PathEscape(name)), nil)
	return err
}

// UpsertParameter 创建或更新 vhost 级运行参数。
func (m *Manager) UpsertParameter(ctx context.Context, cfg *conn.ConnConfig, component, vhost, name string, value any) error {
	_, err := m.do(ctx, http.MethodPut, cfg,
		fmt.Sprintf("parameters/%s/%s/%s", url.PathEscape(component), vhostPath(vhost), url.PathEscape(name)),
		map[string]any{"value": value})
	return err
}

// DeleteParameter 删除 vhost 级运行参数。
func (m *Manager) DeleteParameter(ctx context.Context, cfg *conn.ConnConfig, component, vhost, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg,
		fmt.Sprintf("parameters/%s/%s/%s", url.PathEscape(component), vhostPath(vhost), url.PathEscape(name)), nil)
	return err
}

// UpsertGlobalParameter 创建或更新全局运行参数。
func (m *Manager) UpsertGlobalParameter(ctx context.Context, cfg *conn.ConnConfig, name string, value any) error {
	_, err := m.do(ctx, http.MethodPut, cfg, fmt.Sprintf("global-parameters/%s", url.PathEscape(name)),
		map[string]any{"name": name, "value": value})
	return err
}

// DeleteGlobalParameter 删除全局运行参数。
func (m *Manager) DeleteGlobalParameter(ctx context.Context, cfg *conn.ConnConfig, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("global-parameters/%s", url.PathEscape(name)), nil)
	return err
}

// ExportDefinitions 导出集群定义（除消息外的全部元数据），返回原始 JSON 字节。
func (m *Manager) ExportDefinitions(ctx context.Context, cfg *conn.ConnConfig) ([]byte, error) {
	return m.get(ctx, cfg, "definitions")
}

// ImportDefinitions 导入集群定义（合并到现有定义）。
func (m *Manager) ImportDefinitions(ctx context.Context, cfg *conn.ConnConfig, body any) error {
	_, err := m.post(ctx, cfg, "definitions", body)
	return err
}

// ---------- 次级管理对象：主题权限 / 运维策略 / 用户限额 ----------

// TopicPermissions 返回全集群主题交换权限列表。
func (m *Manager) TopicPermissions(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "topic-permissions")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// UpsertTopicPermission 授予或更新用户在指定 vhost 的主题交换权限。
func (m *Manager) UpsertTopicPermission(ctx context.Context, cfg *conn.ConnConfig, vhost, user, exchange, write, read string) error {
	_, err := m.do(ctx, http.MethodPut, cfg,
		fmt.Sprintf("topic-permissions/%s/%s", vhostPath(vhost), url.PathEscape(user)),
		map[string]any{"exchange": exchange, "write": write, "read": read})
	return err
}

// DeleteTopicPermission 撤销用户在指定 vhost 的主题权限。
func (m *Manager) DeleteTopicPermission(ctx context.Context, cfg *conn.ConnConfig, vhost, user string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg,
		fmt.Sprintf("topic-permissions/%s/%s", vhostPath(vhost), url.PathEscape(user)), nil)
	return err
}

// OperatorPolicies 返回全集群运维策略列表。
func (m *Manager) OperatorPolicies(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "operator-policies")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// UpsertOperatorPolicy 创建或更新运维策略。
func (m *Manager) UpsertOperatorPolicy(ctx context.Context, cfg *conn.ConnConfig, vhost, name string, body map[string]any) error {
	_, err := m.do(ctx, http.MethodPut, cfg, fmt.Sprintf("operator-policies/%s/%s", vhostPath(vhost), url.PathEscape(name)), body)
	return err
}

// DeleteOperatorPolicy 删除运维策略。
func (m *Manager) DeleteOperatorPolicy(ctx context.Context, cfg *conn.ConnConfig, vhost, name string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg, fmt.Sprintf("operator-policies/%s/%s", vhostPath(vhost), url.PathEscape(name)), nil)
	return err
}

// UserLimits 返回全集群用户限额列表。
func (m *Manager) UserLimits(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "user-limits")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// UpsertUserLimit 设置用户限额（max-connections / max-channels）。
func (m *Manager) UpsertUserLimit(ctx context.Context, cfg *conn.ConnConfig, user, limitType string, value int) error {
	_, err := m.do(ctx, http.MethodPut, cfg,
		fmt.Sprintf("user-limits/%s/%s", url.PathEscape(user), url.PathEscape(limitType)),
		map[string]any{"value": value})
	return err
}

// DeleteUserLimit 删除用户指定类型的限额。
func (m *Manager) DeleteUserLimit(ctx context.Context, cfg *conn.ConnConfig, user, limitType string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg,
		fmt.Sprintf("user-limits/%s/%s", url.PathEscape(user), url.PathEscape(limitType)), nil)
	return err
}

// VhostLimits 返回全集群 vhost 级限额列表。
func (m *Manager) VhostLimits(ctx context.Context, cfg *conn.ConnConfig) ([]map[string]any, error) {
	body, err := m.get(ctx, cfg, "vhost-limits")
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(body, &out)
}

// UpsertVhostLimit 设置 vhost 限额（max-connections / max-queues）。
func (m *Manager) UpsertVhostLimit(ctx context.Context, cfg *conn.ConnConfig, vhost, limitType string, value int) error {
	_, err := m.do(ctx, http.MethodPut, cfg,
		fmt.Sprintf("vhost-limits/%s/%s", vhostPath(vhost), url.PathEscape(limitType)),
		map[string]any{"value": value})
	return err
}

// DeleteVhostLimit 删除 vhost 指定类型的限额。
func (m *Manager) DeleteVhostLimit(ctx context.Context, cfg *conn.ConnConfig, vhost, limitType string) error {
	_, err := m.do(ctx, http.MethodDelete, cfg,
		fmt.Sprintf("vhost-limits/%s/%s", vhostPath(vhost), url.PathEscape(limitType)), nil)
	return err
}
