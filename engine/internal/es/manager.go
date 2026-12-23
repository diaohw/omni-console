// Package es 提供 Elasticsearch 集群健康、索引浏览与 DSL 查询能力。
package es

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/elastic/go-elasticsearch/v8/esapi"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
	"omni-console/engine/internal/tlsutil"
)

// Manager Elasticsearch 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*elasticsearch.Client
	tunnel  func(cfg *conn.ConnConfig, target string) (string, error)
}

// NewManager 构造 ES 管理器。tunnel 为可选 SSH 隧道函数。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{clients: map[string]*elasticsearch.Client{}, tunnel: tunnel}
}

func (m *Manager) getClient(cfg *conn.ConnConfig) (*elasticsearch.Client, error) {
	key := cacheKeyOf(cfg)
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.clients[key]
		m.mu.RUnlock()
		if ok {
			idle.Touch(idleKey(key))
			m.touchTunnel(cfg)
			return c, nil
		}
	}
	client, err := buildClient(cfg, m.tunnel)
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return client, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[key]; ok {
		idle.Touch(idleKey(key))
		m.touchTunnel(cfg)
		return existed, nil
	}
	m.clients[key] = client
	idle.Track(idleKey(key), func() error {
		m.evict(key)
		return nil
	})
	return client, nil
}

// touchTunnel 在客户端缓存命中时刷新 SSH 隧道及其登记录取时间。
func (m *Manager) touchTunnel(cfg *conn.ConnConfig) {
	if cfg.SSHHost != "" && m.tunnel != nil {
		_, _ = m.tunnel(cfg, cfg.Address())
	}
}

// evict 移除缓存客户端并关闭空闲 TCP 连接（go-elasticsearch 没有显式 Close）。
func (m *Manager) evict(key string) {
	m.mu.Lock()
	c := m.clients[key]
	delete(m.clients, key)
	m.mu.Unlock()
	idle.Drop(idleKey(key))
	if c != nil {
		if tr, ok := c.Transport.(interface{ CloseIdleConnections() }); ok {
			tr.CloseIdleConnections()
		}
	}
}

// idleKey 空闲登记表的键，跨域共用一张表，用域名做前缀。
func idleKey(key string) string { return "es:" + key }

// buildClient 组装 ES 客户端：SSH 隧道 + TLS（https）。
func buildClient(cfg *conn.ConnConfig, tunnel func(cfg *conn.ConnConfig, target string) (string, error)) (*elasticsearch.Client, error) {
	host, port := cfg.Host, cfg.Port
	if cfg.SSHHost != "" && tunnel != nil {
		local, err := tunnel(cfg, cfg.Address())
		if err != nil {
			return nil, fmt.Errorf("es: SSH 隧道建立失败：%w", err)
		}
		if h, p, e := net.SplitHostPort(local); e == nil {
			host = h
			port, _ = strconv.Atoi(p)
		}
	}
	tlsCfg, enabled, err := tlsutil.Config(cfg, cfg.Host)
	if err != nil {
		return nil, fmt.Errorf("es: %w", err)
	}
	esCfg := elasticsearch.Config{
		Addresses: []string{fmt.Sprintf("http://%s:%d", host, port)},
		Username:  cfg.User,
		Password:  cfg.Password,
	}
	if enabled {
		esCfg.Addresses = []string{fmt.Sprintf("https://%s:%d", host, port)}
		esCfg.Transport = &http.Transport{
			TLSClientConfig: tlsCfg,
			// 与默认 transport 保持一致的连接复用策略
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     90 * time.Second,
		}
	}
	return elasticsearch.NewClient(esCfg)
}

// cacheKeyOf 缓存键 = 连接 ID + TLS 指纹。
func cacheKeyOf(cfg *conn.ConnConfig) string {
	return cfg.ID + "#" + tlsutil.Fingerprint(cfg)
}

// TestConnection 用管理端同一套参数探测集群，供「测试连接」使用。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig, tunnel func(cfg *conn.ConnConfig, target string) (string, error)) error {
	client, err := buildClient(cfg, tunnel)
	if err != nil {
		return err
	}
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

// Invalidate 丢弃某连接的缓存客户端（保存/删除连接后调用）。
func (m *Manager) Invalidate(connID string) {
	if connID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.clients {
		if k == connID || strings.HasPrefix(k, connID+"#") {
			delete(m.clients, k)
			idle.Drop(idleKey(k))
		}
	}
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

// IndexStat 单个索引的体量信息（来自 _cat/indices，bytes=b 时均为字节）。
type IndexStat struct {
	Name      string `json:"name"`
	Health    string `json:"health"`
	Status    string `json:"status"`
	Pri       int    `json:"pri"`
	Rep       int    `json:"rep"`
	DocsCount int64  `json:"docsCount"`
	StoreSize int64  `json:"storeSize"`
}

// IndexStats 返回每个索引的健康、分片数、文档数与磁盘占用，
// 供左侧索引列表显示体量，避免为了看一眼大小再去翻 _cat。
func (m *Manager) IndexStats(ctx context.Context, cfg *conn.ConnConfig) ([]IndexStat, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	res, err := client.Cat.Indices(
		client.Cat.Indices.WithContext(ctx),
		client.Cat.Indices.WithFormat("json"),
		client.Cat.Indices.WithBytes("b"),
		client.Cat.Indices.WithH("index,health,status,pri,rep,docs.count,store.size"),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var rows []map[string]any
	if err := json.NewDecoder(res.Body).Decode(&rows); err != nil {
		return nil, err
	}
	out := make([]IndexStat, 0, len(rows))
	for _, r := range rows {
		name := esString(r["index"])
		if name == "" {
			continue
		}
		out = append(out, IndexStat{
			Name:      name,
			Health:    esString(r["health"]),
			Status:    esString(r["status"]),
			Pri:       int(esInt(r["pri"])),
			Rep:       int(esInt(r["rep"])),
			DocsCount: esInt(r["docs.count"]),
			StoreSize: esInt(r["store.size"]),
		})
	}
	return out, nil
}

// ClusterSummary 集群概览：版本、节点、分片、索引数、文档总数与磁盘占用。
type ClusterSummary struct {
	ClusterName  string `json:"clusterName"`
	Version      string `json:"version"`
	NodeName     string `json:"nodeName"`
	Status       string `json:"status"`
	Nodes        int    `json:"nodes"`
	DataNodes    int    `json:"dataNodes"`
	ActiveShards int    `json:"activeShards"`
	Unassigned   int    `json:"unassigned"`
	IndexCount   int    `json:"indexCount"`
	DocsCount    int64  `json:"docsCount"`
	StoreSize    int64  `json:"storeSize"`
}

// Overview 汇总集群详情。三次请求并行发出，任一失败即返回错误。
func (m *Manager) Overview(ctx context.Context, cfg *conn.ConnConfig) (*ClusterSummary, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	infoRes, err := client.Info(client.Info.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer infoRes.Body.Close()
	var info struct {
		ClusterName string `json:"cluster_name"`
		Name        string `json:"name"`
		Version     struct {
			Number string `json:"number"`
		} `json:"version"`
	}
	if err := json.NewDecoder(infoRes.Body).Decode(&info); err != nil {
		return nil, err
	}

	healthRes, err := client.Cluster.Health(client.Cluster.Health.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer healthRes.Body.Close()
	var hs struct {
		Status       string `json:"status"`
		Nodes        int    `json:"number_of_nodes"`
		DataNodes    int    `json:"number_of_data_nodes"`
		ActiveShards int    `json:"active_shards"`
		Unassigned   int    `json:"unassigned_shards"`
	}
	if err := json.NewDecoder(healthRes.Body).Decode(&hs); err != nil {
		return nil, err
	}

	statsRes, err := client.Cluster.Stats(client.Cluster.Stats.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer statsRes.Body.Close()
	var cs struct {
		Indices struct {
			Count int `json:"count"`
			Docs  struct {
				Count int64 `json:"count"`
			} `json:"docs"`
			Store struct {
				SizeInBytes int64 `json:"size_in_bytes"`
			} `json:"store"`
		} `json:"indices"`
	}
	if err := json.NewDecoder(statsRes.Body).Decode(&cs); err != nil {
		return nil, err
	}

	return &ClusterSummary{
		ClusterName:  info.ClusterName,
		Version:      info.Version.Number,
		NodeName:     info.Name,
		Status:       hs.Status,
		Nodes:        hs.Nodes,
		DataNodes:    hs.DataNodes,
		ActiveShards: hs.ActiveShards,
		Unassigned:   hs.Unassigned,
		IndexCount:   cs.Indices.Count,
		DocsCount:    cs.Indices.Docs.Count,
		StoreSize:    cs.Indices.Store.SizeInBytes,
	}, nil
}

// esString _cat 接口的数值也是字符串，统一取值。
func esString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// esInt 解析 _cat 返回的数字字符串；空值/非法值按 0 处理。
func esInt(v any) int64 {
	s := strings.TrimSpace(esString(v))
	if s == "" {
		return 0
	}
	var n int64
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int64(r-'0')
	}
	return n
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
	res, err := client.Delete(index, id, client.Delete.WithContext(ctx), client.Delete.WithRefresh("true"))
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
