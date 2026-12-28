// Package redis 提供 Redis 键值管理与命令执行能力。

package redis

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
	"omni-console/engine/internal/tlsutil"
)

// ZMember 有序集合成员。
type ZMember struct {
	Member string  `json:"member"`
	Score  float64 `json:"score"`
}

// KeyValue 键值视图（value 类型随键类型变化）。
type KeyValue struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	TTL   int64  `json:"ttl"` // -1 永不过期，-2 不存在
	Value any    `json:"value"`
	// Truncated 为真表示内容超过读取上限、只返回了前缀，前端必须按只读处理。
	Truncated bool  `json:"truncated,omitempty"`
	Size      int64 `json:"size,omitempty"`   // string 为字节数，集合为总条数
	Offset    int64 `json:"offset,omitempty"` // string 分块读取的起始字节偏移
	Page      int64 `json:"page,omitempty"`   // 集合当前页（从 0 开始）
	PageSize  int64 `json:"pageSize,omitempty"`
	// Cursor 是 hash/set 下一次 SCAN 的原始游标，仅用于展示/诊断。
	Cursor uint64 `json:"cursor,omitempty"`
	// Token 是 hash/set 下一页的分页令牌（会话式游标），空表示没有下一页。
	Token string `json:"token,omitempty"`
	// SID 是 hash/set 整表分页的会话号，翻页期间保持不变；换键/换每页条数会换新会话。
	SID string `json:"sid,omitempty"`
	// HasPrev 表示前面还有页（page > 0 且这一页在缓存里）。
	HasPrev bool `json:"hasPrev,omitempty"`
	// Cached 表示这一页来自引擎的整体快照（翻页不需要再碰 Redis）。
	Cached bool `json:"cached,omitempty"`
	// HasMore 表示后面还有数据（list/zset 有下一页，hash/set 还有未取完的元素）。
	HasMore bool `json:"hasMore,omitempty"`
}

// DefaultPageSize 集合类默认每页条数。
const DefaultPageSize int64 = 20

// MaxPageSize 单页条数上限，防止一次拉太多把前端压死。
const MaxPageSize int64 = 500

// GetOptions 值读取选项：string 按字节分块，集合按页取。
type GetOptions struct {
	MaxString  int64  // string 单次读取字节上限
	ByteOffset int64  // string 起始字节偏移
	Page       int64  // 集合页码，从 0 开始（list/zset/stream 按下标定位）
	PageSize   int64  // 集合每页条数
	Cursor     uint64 // hash/set 原始 SCAN 游标（仅首次/调试用）
	Token      string // hash/set 会话式分页令牌，由上一页返回
	SID        string // hash/set 整表分页会话号，翻页期间原样带回
}

func (o GetOptions) normalized() GetOptions {
	if o.MaxString <= 0 {
		o.MaxString = MaxStringBytes
	}
	if o.ByteOffset < 0 {
		o.ByteOffset = 0
	}
	if o.Page < 0 {
		o.Page = 0
	}
	if o.PageSize <= 0 {
		o.PageSize = DefaultPageSize
	}
	if o.PageSize > MaxPageSize {
		o.PageSize = MaxPageSize
	}
	return o
}

// MaxStringBytes 单次读取 string 值的默认上限。
// 一个几十 MB 的 JSON 值足以把浏览器渲染线程压死（表现为点一下就白屏），
// 所以读取侧先截断，让前端能以「超出预览上限」的方式安全展示。
const MaxStringBytes int64 = 2 << 20

// MaxCollectionItems 单次读取集合类（list/hash/set/zset/stream）的成员数上限。
// satelliteList 这类键可能只有几十个成员，但单条就是几 MB，全量拉取同样会拖死前端。
const MaxCollectionItems int64 = 200

// MaxElementBytes 单个成员的字节上限，超出部分截断并加省略标记。
const MaxElementBytes = 64 << 10

// MaxElementReadBytes 单条明细读取的上限。
// 列表视图里的单条是截断过的，编辑前要在明细接口里回读原值；这里给到 8 MB，
// 覆盖 satelliteList 这种单条 2–3 MB 的 JSON，再大就只读展示。
const MaxElementReadBytes int64 = 8 << 20

func clipElement(s string) string {
	if len(s) <= MaxElementBytes {
		return s
	}
	// 按字节截断后去掉可能被切断的半个 UTF-8 字符
	cut := MaxElementBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + "…(已截断)"
}

// Manager Redis 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*redis.Client
	tunnel  func(cfg *conn.ConnConfig, target string) (string, error)

	pagedMu    sync.Mutex
	pagedScans map[string]*pagedScan

	// keyScans 键浏览的分页会话（SCAN 同批剩余项暂存在这里，见 KeysPage）
	keysMu    sync.Mutex
	keyScans  map[uint64]*keyScan
	keyScanID uint64

	// snaps hash/set 的整体快照缓存：有快照时翻页是切片，没快照才退回按页扫
	snaps *snapshotStore
}

// NewManager 构造 Redis 管理器。tunnel 为可选 SSH 隧道函数。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{
		clients:    map[string]*redis.Client{},
		tunnel:     tunnel,
		pagedScans: map[string]*pagedScan{},
		keyScans:   map[uint64]*keyScan{},
		snaps:      newSnapshotStore(),
	}
}

// ownerOf 拼出会话归属标识（连接 ID + 库），防止不同连接的同名键互相串页。
func ownerOf(cfg *conn.ConnConfig) string {
	return fmt.Sprintf("%s#%s", cfg.ID, cfg.Database)
}

const (
	// pagedScanTTL 会话闲置多久回收。
	pagedScanTTL = 10 * time.Minute
	// pagedScanMaxPages 单个会话最多缓存多少页，再多就把最早的页丢掉（翻回去会重新扫）。
	pagedScanMaxPages = 200
	// pagedScanMaxSessions 同时保留的会话数上限。
	pagedScanMaxSessions = 32
)

// getClient 返回连接配置对应的 Redis 客户端（带 SSH 隧道与 TLS）。
//
// 隧道或 TLS 配置有误时，返回一个「每次拨号都直接报错」的客户端：
// 调用方在第一条命令上就能拿到准确原因，不必让十几个方法都多一个 error 返回值。
func (m *Manager) getClient(cfg *conn.ConnConfig) *redis.Client {
	opts, cacheKey, err := m.optionsOf(cfg)
	if err != nil {
		return failClient(err)
	}
	if cfg.ID == "" {
		return redis.NewClient(opts)
	}
	m.mu.RLock()
	c, ok := m.clients[cacheKey]
	m.mu.RUnlock()
	if ok {
		idle.Touch(idleKey(cacheKey))
		return c
	}
	client := redis.NewClient(opts)
	// 并发首连可能已写入缓存，复用已有客户端并关掉本次多余的
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[cacheKey]; ok {
		_ = client.Close()
		idle.Touch(idleKey(cacheKey))
		return existed
	}
	m.clients[cacheKey] = client
	idle.Track(idleKey(cacheKey), func() error {
		m.evict(cacheKey)
		return nil
	})
	return client
}

// evict 关闭并移除单个缓存客户端（空闲回收与配置变更共用）。
func (m *Manager) evict(cacheKey string) {
	m.mu.Lock()
	c, ok := m.clients[cacheKey]
	delete(m.clients, cacheKey)
	m.mu.Unlock()
	idle.Drop(idleKey(cacheKey))
	if ok {
		_ = c.Close()
	}
}

// idleKey 空闲登记表的键，跨域共用一张表，用域名做前缀。
func idleKey(cacheKey string) string { return "redis:" + cacheKey }

// optionsOf 组装客户端参数与缓存键。
//
// 缓存键带上 TLS 指纹：改了「启用 TLS / 换证书」之后如果还复用旧客户端，
// 表现就是配置明明改对了却一直连不上（和 Kafka 那次超时是同一类坑）。
func (m *Manager) optionsOf(cfg *conn.ConnConfig) (*redis.Options, string, error) {
	addr := cfg.Address()
	if cfg.SSHHost != "" && m.tunnel != nil {
		local, err := m.tunnel(cfg, cfg.Address())
		if err != nil {
			return nil, "", fmt.Errorf("redis: SSH 隧道建立失败：%w", err)
		}
		addr = local
	}
	db := 0
	if cfg.Database != "" {
		if n, err := strconv.Atoi(cfg.Database); err == nil {
			db = n
		}
	}
	opts := &redis.Options{
		Addr:     addr,
		Username: cfg.User,
		Password: cfg.Password,
		DB:       db,
	}
	// 证书校验必须用用户填写的真实主机名：走隧道时 addr 已变成 127.0.0.1:port
	tlsCfg, enabled, err := tlsutil.Config(cfg, cfg.Host)
	if err != nil {
		return nil, "", fmt.Errorf("redis: %w", err)
	}
	if enabled {
		opts.TLSConfig = tlsCfg
	}
	cacheKey := fmt.Sprintf("%s#%d#%s", cfg.ID, db, tlsutil.Fingerprint(cfg))
	return opts, cacheKey, nil
}

// failClient 返回一个拨号即失败的客户端，把配置错误延后到命令执行时报出。
func failClient(err error) *redis.Client {
	return redis.NewClient(&redis.Options{
		Dialer: func(context.Context, string, string) (net.Conn, error) { return nil, err },
	})
}

// TestConnection 用管理端同一套参数（隧道 + TLS）探测实例，供「测试连接」使用。
// 与读写路径不同，这里不复用缓存，始终按当前表单里的参数新建客户端。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig) error {
	opts, _, err := (&Manager{}).optionsOf(cfg)
	if err != nil {
		return err
	}
	// 关掉重试：否则「TLS 打在明文端口上」会被重试掩盖成一句 context deadline exceeded
	opts.MaxRetries = -1
	opts.DialTimeout = 5 * time.Second
	client := redis.NewClient(opts)
	defer client.Close()
	return explain(cfg, client.Ping(ctx).Err())
}

// explain 把常见的 TLS / 网络错误翻译成可操作提示。
func explain(cfg *conn.ConnConfig, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "first record does not look like a tls handshake"),
		strings.Contains(msg, "tls:"), strings.Contains(msg, "handshake"):
		return fmt.Errorf("redis: TLS 握手失败（当前已启用 TLS）。请确认实例是否开启 TLS；未开启请关闭「TLS 加密」：%v", err)
	case errors.Is(err, context.DeadlineExceeded):
		hint := "请确认地址、端口与网络连通性"
		if cfg.SSL != nil && cfg.SSL.Enabled {
			hint = "当前已启用 TLS，请确认实例是否为 TLS 端口（默认 6380 / rediss://），以及证书校验模式"
		}
		if cfg.SSHHost != "" {
			hint += "；已配置 SSH 隧道，请检查跳板机地址与账号"
		}
		return fmt.Errorf("redis: 连接 %s 超时，%s：%v", cfg.Address(), hint, err)
	}
	return err
}

// Invalidate 丢弃某连接的缓存客户端（保存/删除连接后调用）。
func (m *Manager) Invalidate(id string) {
	if id == "" {
		return
	}
	m.mu.Lock()
	var drop []*redis.Client
	for k, c := range m.clients {
		if k == id || strings.HasPrefix(k, id+"#") {
			drop = append(drop, c)
			delete(m.clients, k)
			idle.Drop(idleKey(k))
		}
	}
	m.mu.Unlock()
	for _, c := range drop {
		_ = c.Close()
	}
}

// Close 关闭所有客户端。
func (m *Manager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]*redis.Client{}
	m.mu.Unlock()
	for _, c := range clients {
		_ = c.Close()
	}
}
