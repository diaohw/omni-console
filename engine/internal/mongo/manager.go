// Package mongo 提供 MongoDB 文档查询与元数据浏览能力。
package mongo

import (
	"context"
	"fmt"
	"net"
	neturl "net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
	"omni-console/engine/internal/tlsutil"
)

// Manager MongoDB 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*mongo.Client
	tunnel  func(cfg *conn.ConnConfig, target string) (string, error)
}

// NewManager 构造 MongoDB 管理器。tunnel 为可选 SSH 隧道函数。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{clients: map[string]*mongo.Client{}, tunnel: tunnel}
}

func (m *Manager) getClient(ctx context.Context, cfg *conn.ConnConfig) (*mongo.Client, error) {
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.clients[cacheKeyOf(cfg)]
		m.mu.RUnlock()
		if ok {
			idle.Touch(idleKey(cacheKeyOf(cfg)))
			m.touchTunnel(cfg)
			return c, nil
		}
	}
	opts, err := clientOptions(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.SSHHost != "" && m.tunnel != nil {
		// 隧道建立失败必须显式报错：静默回落到直连会让人误以为隧道已经生效
		local, err := m.tunnel(cfg, cfg.Address())
		if err != nil {
			return nil, fmt.Errorf("mongodb: SSH 隧道建立失败：%w", err)
		}
		if h, p, e := net.SplitHostPort(local); e == nil {
			port, _ := strconv.Atoi(p)
			opts.SetHosts([]string{fmt.Sprintf("%s:%d", h, port)})
		}
	}
	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return client, nil
	}
	// 并发首连可能已写入缓存，复用已有客户端并关掉本次多余的
	key := cacheKeyOf(cfg)
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[key]; ok {
		_ = client.Disconnect(ctx)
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

// evict 断开并移除单个缓存客户端（空闲回收与配置变更共用）。
func (m *Manager) evict(key string) {
	m.mu.Lock()
	c, ok := m.clients[key]
	delete(m.clients, key)
	m.mu.Unlock()
	idle.Drop(idleKey(key))
	if ok {
		_ = c.Disconnect(context.Background())
	}
}

// idleKey 空闲登记表的键，跨域共用一张表，用域名做前缀。
func idleKey(key string) string { return "mongo:" + key }

// clientOptions 组装客户端参数：凭据（URL 转义）+ TLS。
// TLS 证书校验使用用户填写的真实主机名，走隧道时连接地址会变成 127.0.0.1。
func clientOptions(cfg *conn.ConnConfig) (*options.ClientOptions, error) {
	uri := fmt.Sprintf("mongodb://%s:%d", cfg.Host, cfg.Port)
	if cfg.User != "" {
		uri = fmt.Sprintf("mongodb://%s:%s@%s:%d",
			neturl.QueryEscape(cfg.User), neturl.QueryEscape(cfg.Password), cfg.Host, cfg.Port)
	}
	opts := options.Client().ApplyURI(uri).
		SetConnectTimeout(5 * time.Second).
		SetServerSelectionTimeout(5 * time.Second)
	tlsCfg, enabled, err := tlsutil.Config(cfg, cfg.Host)
	if err != nil {
		return nil, fmt.Errorf("mongodb: %w", err)
	}
	if enabled {
		opts.SetTLSConfig(tlsCfg)
	}
	return opts, nil
}

// cacheKeyOf 缓存键 = 连接 ID + TLS 指纹（改证书 / 开关 TLS 后必须重建客户端）。
func cacheKeyOf(cfg *conn.ConnConfig) string {
	return cfg.ID + "#" + tlsutil.Fingerprint(cfg)
}

// TestConnection 用管理端同一套参数探测实例，供「测试连接」使用。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig) error {
	opts, err := clientOptions(cfg)
	if err != nil {
		return err
	}
	opts.SetServerSelectionTimeout(6 * time.Second)
	client, err := mongo.Connect(opts)
	if err != nil {
		return explainTestError(cfg, err)
	}
	defer client.Disconnect(ctx)
	return explainTestError(cfg, client.Ping(ctx, nil))
}

// explainTestError 把 server selection / TLS 相关报错翻译成可操作提示。
func explainTestError(cfg *conn.ConnConfig, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "server selection timeout"):
		hint := "请确认地址、端口与网络连通性"
		if cfg.SSL != nil && cfg.SSL.Enabled {
			hint = "当前已启用 TLS，请确认实例是否开启 TLS（自签证书选择「加密，不校验证书」）"
		}
		if cfg.SSHHost != "" {
			hint += "；已配置 SSH 隧道，请检查跳板机地址与账号"
		}
		return fmt.Errorf("mongodb: 连接 %s 失败，%s：%v", cfg.Address(), hint, err)
	case strings.Contains(msg, "tls:"), strings.Contains(msg, "x509:"):
		return fmt.Errorf("mongodb: TLS 握手或证书校验失败：%v", err)
	}
	return err
}

// Invalidate 丢弃某连接的缓存客户端（保存/删除连接后调用）。
func (m *Manager) Invalidate(connID string) {
	if connID == "" {
		return
	}
	m.mu.Lock()
	var drop []*mongo.Client
	for k, c := range m.clients {
		if k == connID || strings.HasPrefix(k, connID+"#") {
			drop = append(drop, c)
			delete(m.clients, k)
			idle.Drop(idleKey(k))
		}
	}
	m.mu.Unlock()
	for _, c := range drop {
		_ = c.Disconnect(context.Background())
	}
}

// Databases 列出数据库。
func (m *Manager) Databases(ctx context.Context, cfg *conn.ConnConfig) ([]string, error) {
	client, err := m.getClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return client.ListDatabaseNames(ctx, bson.D{})
}

// Collections 列出指定数据库的集合。
func (m *Manager) Collections(ctx context.Context, cfg *conn.ConnConfig, db string) ([]string, error) {
	client, err := m.getClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return client.Database(db).ListCollectionNames(ctx, bson.D{})
}

// Find 按 filter 查询文档，返回归一化后的 map 列表。
// skip 为可选参数（不传按 0 处理），用于分页。
func (m *Manager) Find(ctx context.Context, cfg *conn.ConnConfig, db, coll, filterJSON string, limit int, skip ...int) ([]map[string]any, error) {
	o := FindOpts{Limit: limit}
	if len(skip) > 0 {
		o.Skip = skip[0]
	}
	return m.FindWithOpts(ctx, cfg, db, coll, filterJSON, o)
}

// FindOpts 查询选项：分页 + 排序。
type FindOpts struct {
	Limit int
	Skip  int
	// SortField 排序字段，支持 a.b 这种嵌套路径；空表示按服务端自然顺序
	SortField string
	// SortDir 1 升序，-1 降序；0 按升序
	SortDir int
}

// FindWithOpts 带排序的查询。排序按 BSON 值比较，数字字段就是数值序。
func (m *Manager) FindWithOpts(ctx context.Context, cfg *conn.ConnConfig, db, coll, filterJSON string, o FindOpts) ([]map[string]any, error) {
	client, err := m.getClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	filter := bson.M{}
	if filterJSON != "" {
		if err := bson.UnmarshalExtJSON([]byte(filterJSON), true, &filter); err != nil {
			return nil, fmt.Errorf("mongo: 非法 filter JSON: %w", err)
		}
	}
	opts := options.Find()
	if o.Limit > 0 {
		opts.SetLimit(int64(o.Limit))
	}
	if o.Skip > 0 {
		opts.SetSkip(int64(o.Skip))
	}
	if f := strings.TrimSpace(o.SortField); f != "" {
		dir := 1
		if o.SortDir < 0 {
			dir = -1
		}
		opts.SetSort(bson.D{{Key: f, Value: dir}})
	}
	cursor, err := client.Database(db).Collection(coll).Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	out := []map[string]any{}
	for cursor.Next(ctx) {
		var doc map[string]any
		if err := cursor.Decode(&doc); err != nil {
			return nil, err
		}
		if id, ok := doc["_id"]; ok {
			doc["_id"] = formatID(id)
		}
		out = append(out, doc)
	}
	return out, cursor.Err()
}

// Count 统计 filter 命中的文档数，供前端显示总数与页码。
func (m *Manager) Count(ctx context.Context, cfg *conn.ConnConfig, db, coll, filterJSON string) (int64, error) {
	client, err := m.getClient(ctx, cfg)
	if err != nil {
		return 0, err
	}
	filter := bson.M{}
	if filterJSON != "" {
		if err := bson.UnmarshalExtJSON([]byte(filterJSON), true, &filter); err != nil {
			return 0, fmt.Errorf("mongo: 非法 filter JSON: %w", err)
		}
	}
	return client.Database(db).Collection(coll).CountDocuments(ctx, filter)
}

// InsertDoc 插入一条文档（docJSON 为扩展 JSON）。
func (m *Manager) InsertDoc(ctx context.Context, cfg *conn.ConnConfig, db, coll, docJSON string) error {
	client, err := m.getClient(ctx, cfg)
	if err != nil {
		return err
	}
	doc := bson.M{}
	if docJSON != "" {
		if err := bson.UnmarshalExtJSON([]byte(docJSON), true, &doc); err != nil {
			return fmt.Errorf("mongo: 非法文档 JSON: %w", err)
		}
	}
	_, err = client.Database(db).Collection(coll).InsertOne(ctx, doc)
	return err
}

// UpdateDoc 按 filter 更新一条文档。
func (m *Manager) UpdateDoc(ctx context.Context, cfg *conn.ConnConfig, db, coll, filterJSON, updateJSON string) error {
	client, err := m.getClient(ctx, cfg)
	if err != nil {
		return err
	}
	filter := bson.M{}
	if filterJSON != "" {
		if err := bson.UnmarshalExtJSON([]byte(filterJSON), true, &filter); err != nil {
			return fmt.Errorf("mongo: 非法 filter JSON: %w", err)
		}
	}
	update := bson.M{}
	if updateJSON != "" {
		if err := bson.UnmarshalExtJSON([]byte(updateJSON), true, &update); err != nil {
			return fmt.Errorf("mongo: 非法 update JSON: %w", err)
		}
	}
	_, err = client.Database(db).Collection(coll).UpdateOne(ctx, filter, update)
	return err
}

// DeleteDoc 按 filter 删除一条文档。
func (m *Manager) DeleteDoc(ctx context.Context, cfg *conn.ConnConfig, db, coll, filterJSON string) error {
	client, err := m.getClient(ctx, cfg)
	if err != nil {
		return err
	}
	filter := bson.M{}
	if filterJSON != "" {
		if err := bson.UnmarshalExtJSON([]byte(filterJSON), true, &filter); err != nil {
			return fmt.Errorf("mongo: 非法 filter JSON: %w", err)
		}
	}
	_, err = client.Database(db).Collection(coll).DeleteOne(ctx, filter)
	return err
}

// Close 关闭所有客户端。
func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]*mongo.Client{}
	m.mu.Unlock()
	for _, c := range clients {
		_ = c.Disconnect(ctx)
	}
}

func formatID(id any) string {
	switch v := id.(type) {
	case bson.ObjectID:
		return v.Hex()
	default:
		return fmt.Sprintf("%v", id)
	}
}
