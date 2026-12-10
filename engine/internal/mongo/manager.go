// Package mongo 提供 MongoDB 文档查询与元数据浏览能力。
package mongo

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"omni-console/engine/internal/conn"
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
		c, ok := m.clients[cfg.ID]
		m.mu.RUnlock()
		if ok {
			return c, nil
		}
	}
	host, port := cfg.Host, cfg.Port
	if cfg.SSHHost != "" && m.tunnel != nil {
		if local, err := m.tunnel(cfg, cfg.Address()); err == nil {
			if h, p, e := net.SplitHostPort(local); e == nil {
				host = h
				port, _ = strconv.Atoi(p)
			}
		}
	}
	// 无认证实例不拼凭据；有账号时对用户名/密码做 URL 转义，避免特殊字符破坏 URI
	uri := fmt.Sprintf("mongodb://%s:%d", host, port)
	if cfg.User != "" {
		uri = fmt.Sprintf("mongodb://%s:%s@%s:%d",
			url.QueryEscape(cfg.User), url.QueryEscape(cfg.Password), host, port)
	}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri).
		SetConnectTimeout(5 * time.Second).
		SetServerSelectionTimeout(5 * time.Second))
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return client, nil
	}
	// 并发首连可能已写入缓存，复用已有客户端并关掉本次多余的
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[cfg.ID]; ok {
		_ = client.Disconnect(ctx)
		return existed, nil
	}
	m.clients[cfg.ID] = client
	return client, nil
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
	if limit > 0 {
		opts.SetLimit(int64(limit))
	}
	if len(skip) > 0 && skip[0] > 0 {
		opts.SetSkip(int64(skip[0]))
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
	case primitive.ObjectID:
		return v.Hex()
	default:
		return fmt.Sprintf("%v", id)
	}
}
