// Package es 提供 Elasticsearch 集群健康、索引浏览与 DSL 查询能力。
package es

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/elastic/go-elasticsearch/v8/esapi"

	"omni-console/engine/internal/conn"
)

// Manager Elasticsearch 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*elasticsearch.Client
}

// NewManager 构造 ES 管理器。
func NewManager() *Manager {
	return &Manager{clients: map[string]*elasticsearch.Client{}}
}

func (m *Manager) getClient(cfg *conn.ConnConfig) (*elasticsearch.Client, error) {
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.clients[cfg.ID]
		m.mu.RUnlock()
		if ok {
			return c, nil
		}
	}
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{fmt.Sprintf("http://%s:%d", cfg.Host, cfg.Port)},
		Username:  cfg.User,
		Password:  cfg.Password,
	})
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return client, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[cfg.ID]; ok {
		return existed, nil
	}
	m.clients[cfg.ID] = client
	return client, nil
}

// Health 返回集群健康信息。
func (m *Manager) Health(ctx context.Context, cfg *conn.ConnConfig) (map[string]any, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	res, err := client.Cluster.Health(client.Cluster.Health.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return decodeMap(res.Body)
}

// Indices 返回索引名列表。
func (m *Manager) Indices(ctx context.Context, cfg *conn.ConnConfig) ([]string, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	res, err := client.Cat.Indices(
		client.Cat.Indices.WithContext(ctx),
		client.Cat.Indices.WithFormat("json"),
		client.Cat.Indices.WithH("index"),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var rows []map[string]any
	if err := json.NewDecoder(res.Body).Decode(&rows); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if idx, ok := r["index"].(string); ok {
			out = append(out, idx)
		}
	}
	return out, nil
}

// Mapping 返回索引映射。
func (m *Manager) Mapping(ctx context.Context, cfg *conn.ConnConfig, index string) (map[string]any, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	res, err := client.Indices.GetMapping(
		client.Indices.GetMapping.WithContext(ctx),
		client.Indices.GetMapping.WithIndex(index),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return decodeMap(res.Body)
}

// Search 执行 DSL 查询，body 为查询 JSON。
func (m *Manager) Search(ctx context.Context, cfg *conn.ConnConfig, index, body string) (map[string]any, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	opts := []func(*esapi.SearchRequest){
		client.Search.WithContext(ctx),
		client.Search.WithIndex(index),
	}
	if body != "" {
		opts = append(opts, client.Search.WithBody(strings.NewReader(body)))
	}
	res, err := client.Search(opts...)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return decodeMap(res.Body)
}

// IndexDoc 索引一条文档（docJSON 为文档 JSON，含 _id 可选）。
// IndexDoc 写入文档。id 非空时按指定 ID 覆盖写，否则由 ES 生成；写后立即刷新以便马上能搜到。
func (m *Manager) IndexDoc(ctx context.Context, cfg *conn.ConnConfig, index, id, docJSON string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	opts := []func(*esapi.IndexRequest){
		client.Index.WithContext(ctx),
		client.Index.WithRefresh("true"),
	}
	if id != "" {
		opts = append(opts, client.Index.WithDocumentID(id))
	}
	res, err := client.Index(index, strings.NewReader(docJSON), opts...)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		return fmt.Errorf("es: index 失败: %s", string(body))
	}
	return nil
}

// DeleteDoc 按文档 ID 删除文档。
func (m *Manager) DeleteDoc(ctx context.Context, cfg *conn.ConnConfig, index, id string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	res, err := client.Delete(index, id, client.Delete.WithContext(ctx))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		return fmt.Errorf("es: delete 失败: %s", string(body))
	}
	return nil
}

// Close 清空客户端缓存（客户端无显式关闭接口）。
func (m *Manager) Close() {
	m.mu.Lock()
	m.clients = map[string]*elasticsearch.Client{}
	m.mu.Unlock()
}

func decodeMap(r io.Reader) (map[string]any, error) {
	var out map[string]any
	if err := json.NewDecoder(r).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}
