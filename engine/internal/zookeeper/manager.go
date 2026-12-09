// Package zookeeper 提供 Zookeeper 节点树浏览与数据查看能力。
package zookeeper

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-zookeeper/zk"

	"omni-console/engine/internal/conn"
)

// NodeInfo 节点信息。
type NodeInfo struct {
	Path      string `json:"path"`
	Data      string `json:"data"`
	Version   int32  `json:"version"`
	Ctime     int64  `json:"ctime"`
	Ephemeral bool   `json:"ephemeral"`
}

// Manager Zookeeper 管理器。
// 引擎单例、被多个 HTTP 请求并发调用，连接缓存必须加锁。
type Manager struct {
	mu    sync.RWMutex
	conns map[string]*zk.Conn
}

// NewManager 构造 Zookeeper 管理器。
func NewManager() *Manager {
	return &Manager{conns: map[string]*zk.Conn{}}
}

const (
	defaultSessionTimeout = 10 * time.Second
	defaultConnectTimeout = 8 * time.Second
)

// sessionTimeoutOf 解析会话超时：extra.sessionTimeoutSeconds 覆盖默认值（2~120 秒）。
func sessionTimeoutOf(cfg *conn.ConnConfig) time.Duration {
	if v := strings.TrimSpace(cfg.Extra["sessionTimeoutSeconds"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 2 && n <= 120 {
			return time.Duration(n) * time.Second
		}
	}
	return defaultSessionTimeout
}

// authSchemeOf 返回认证 scheme，默认 digest（ZooKeeper 原生 ACL）。
func authSchemeOf(cfg *conn.ConnConfig) string {
	if s := strings.ToLower(strings.TrimSpace(cfg.Extra["zkAuthScheme"])); s != "" {
		return s
	}
	return "digest"
}

// authPayloadOf 返回 AddAuth 凭据；未填用户时返回 nil，表示连无认证集群。
// digest scheme 要求 "user:password" 形式。
func authPayloadOf(cfg *conn.ConnConfig) []byte {
	if cfg.User == "" {
		return nil
	}
	return []byte(cfg.User + ":" + cfg.Password)
}

// waitConnected 等会话建立，避免把"还没连上"误判成节点不存在。
func waitConnected(c *zk.Conn, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if c.State() == zk.StateHasSession {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("zk: %s 内未建立会话，检查地址与网络", timeout)
}

func (m *Manager) getConn(cfg *conn.ConnConfig) (*zk.Conn, error) {
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.conns[cfg.ID]
		m.mu.RUnlock()
		if ok {
			return c, nil
		}
	}
	c, _, err := zk.Connect([]string{cfg.Address()}, sessionTimeoutOf(cfg))
	if err != nil {
		return nil, err
	}
	if err := waitConnected(c, defaultConnectTimeout); err != nil {
		c.Close()
		return nil, err
	}
	if payload := authPayloadOf(cfg); payload != nil {
		if err := c.AddAuth(authSchemeOf(cfg), payload); err != nil {
			c.Close()
			return nil, fmt.Errorf("zk: 认证失败: %w", err)
		}
	}
	if cfg.ID == "" {
		return c, nil
	}
	// 并发首连可能已写入缓存，复用已有连接并关掉本次多余的
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.conns[cfg.ID]; ok {
		c.Close()
		return existed, nil
	}
	m.conns[cfg.ID] = c
	return c, nil
}

// Children 返回节点子节点名列表。
func (m *Manager) Children(ctx context.Context, cfg *conn.ConnConfig, path string) ([]string, error) {
	c, err := m.getConn(cfg)
	if err != nil {
		return nil, err
	}
	children, _, err := c.Children(path)
	return children, err
}

// Get 返回节点数据与状态。
func (m *Manager) Get(ctx context.Context, cfg *conn.ConnConfig, path string) (*NodeInfo, error) {
	c, err := m.getConn(cfg)
	if err != nil {
		return nil, err
	}
	data, stat, err := c.Get(path)
	if err != nil {
		return nil, err
	}
	return &NodeInfo{
		Path:      path,
		Data:      string(data),
		Version:   stat.Version,
		Ctime:     stat.Ctime,
		Ephemeral: stat.EphemeralOwner != 0,
	}, nil
}

// Create 创建节点（持久节点）。
func (m *Manager) Create(ctx context.Context, cfg *conn.ConnConfig, path, data string) error {
	c, err := m.getConn(cfg)
	if err != nil {
		return err
	}
	_, err = c.Create(path, []byte(data), 0, zk.WorldACL(zk.PermAll))
	return err
}

// Set 设置节点数据。
func (m *Manager) Set(ctx context.Context, cfg *conn.ConnConfig, path, data string) error {
	c, err := m.getConn(cfg)
	if err != nil {
		return err
	}
	_, err = c.Set(path, []byte(data), -1)
	return err
}

// Delete 删除节点（version=-1 表示任意版本）。
func (m *Manager) Delete(ctx context.Context, cfg *conn.ConnConfig, path string) error {
	c, err := m.getConn(cfg)
	if err != nil {
		return err
	}
	return c.Delete(path, -1)
}

// Close 关闭所有连接。
func (m *Manager) Close() {
	m.mu.Lock()
	conns := m.conns
	m.conns = map[string]*zk.Conn{}
	m.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
}
