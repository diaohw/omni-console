// Package zookeeper 提供 Zookeeper 节点树浏览与数据查看能力。
package zookeeper

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-zookeeper/zk"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
	"omni-console/engine/internal/tlsutil"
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
	mu     sync.RWMutex
	conns  map[string]*zk.Conn
	tunnel func(cfg *conn.ConnConfig, target string) (string, error)
}

// NewManager 构造 Zookeeper 管理器。tunnel 为可选 SSH 隧道函数（可为 nil）。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{conns: map[string]*zk.Conn{}, tunnel: tunnel}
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
	key := cacheKeyOf(cfg)
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.conns[key]
		m.mu.RUnlock()
		if ok {
			idle.Touch(idleKey(key))
			m.touchTunnel(cfg)
			return c, nil
		}
	}
	c, err := connOf(cfg, m.tunnel)
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return c, nil
	}
	// 并发首连可能已写入缓存，复用已有连接并关掉本次多余的
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.conns[key]; ok {
		c.Close()
		idle.Touch(idleKey(key))
		m.touchTunnel(cfg)
		return existed, nil
	}
	m.conns[key] = c
	idle.Track(idleKey(key), func() error {
		m.evict(key)
		return nil
	})
	return c, nil
}

// touchTunnel 在连接缓存命中时刷新 SSH 隧道的空闲时间。
func (m *Manager) touchTunnel(cfg *conn.ConnConfig) {
	if cfg.SSHHost != "" && m.tunnel != nil {
		_, _ = m.tunnel(cfg, cfg.Address())
	}
}

// evict 关闭并移除单个缓存连接（空闲回收与配置变更共用）。
func (m *Manager) evict(key string) {
	m.mu.Lock()
	c, ok := m.conns[key]
	delete(m.conns, key)
	m.mu.Unlock()
	idle.Drop(idleKey(key))
	if ok && c != nil {
		c.Close()
	}
}

// idleKey 空闲登记表的键，跨域共用一张表，用域名做前缀。
func idleKey(key string) string { return "zk:" + key }

// connOf 建立 ZooKeeper 连接：SSH 隧道 + TLS + 认证。
func connOf(cfg *conn.ConnConfig, tunnel func(*conn.ConnConfig, string) (string, error)) (*zk.Conn, error) {
	addr := cfg.Address()
	if cfg.SSHHost != "" && tunnel != nil {
		local, err := tunnel(cfg, cfg.Address())
		if err != nil {
			return nil, fmt.Errorf("zk: SSH 隧道建立失败：%w", err)
		}
		addr = local
	}
	tlsCfg, enabled, err := tlsutil.Config(cfg, cfg.Host)
	if err != nil {
		return nil, fmt.Errorf("zk: %w", err)
	}
	var c *zk.Conn
	if enabled {
		// go-zookeeper v1.0.3 没有 WithTLS，用自定义拨号器完成 TLS 握手
		dialer := func(network, address string, timeout time.Duration) (net.Conn, error) {
			return dialTLS(network, address, timeout, tlsCfg)
		}
		c, _, err = zk.Connect([]string{addr}, sessionTimeoutOf(cfg), zk.WithDialer(dialer))
	} else {
		c, _, err = zk.Connect([]string{addr}, sessionTimeoutOf(cfg))
	}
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
	return c, nil
}

// dialTLS 拨号后立即做 TLS 握手（zk 的 Dialer 签名带 timeout）。
func dialTLS(network, address string, timeout time.Duration, cfg *tls.Config) (net.Conn, error) {
	conn, err := (&net.Dialer{Timeout: timeout}).Dial(network, address)
	if err != nil {
		return nil, err
	}
	tlsConn := tls.Client(conn, cfg)
	if err := tlsConn.Handshake(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tlsConn, nil
}

// cacheKeyOf 缓存键 = 连接 ID + TLS 指纹（改证书 / 开关 TLS 后必须重建连接）。
func cacheKeyOf(cfg *conn.ConnConfig) string {
	return cfg.ID + "#" + tlsutil.Fingerprint(cfg)
}

// TestConnection 用管理端同一套参数探测集群，供「测试连接」使用。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig, tunnel func(*conn.ConnConfig, string) (string, error)) error {
	c, err := connOf(cfg, tunnel)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, _, err := c.Get("/"); err != nil && !errors.Is(err, zk.ErrNoNode) {
		return err
	}
	return nil
}

// Invalidate 丢弃某连接的缓存连接（保存/删除连接后调用）。
func (m *Manager) Invalidate(connID string) {
	if connID == "" {
		return
	}
	m.mu.Lock()
	var drop []*zk.Conn
	for k, c := range m.conns {
		if k == connID || strings.HasPrefix(k, connID+"#") {
			drop = append(drop, c)
			delete(m.conns, k)
			idle.Drop(idleKey(k))
		}
	}
	m.mu.Unlock()
	for _, c := range drop {
		c.Close()
	}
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
