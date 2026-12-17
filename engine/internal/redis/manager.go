// Package redis 提供 Redis 键值管理与命令执行能力。
package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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

	// snaps hash/set 的整体快照缓存：有快照时翻页是切片，没快照才退回按页扫
	snaps *snapshotStore
}

// NewManager 构造 Redis 管理器。tunnel 为可选 SSH 隧道函数。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{
		clients:    map[string]*redis.Client{},
		tunnel:     tunnel,
		pagedScans: map[string]*pagedScan{},
		snaps:      newSnapshotStore(),
	}
}

// ownerOf 拼出会话归属标识（连接 ID + 库），防止不同连接的同名键互相串页。
func ownerOf(cfg *conn.ConnConfig) string {
	return fmt.Sprintf("%s#%s", cfg.ID, cfg.Database)
}

// pagedScan hash/set 的整表分页会话。
// SCAN 游标只能单向走，想支持「上一页」就必须在服务端把走过的页留住：
// 首次请求开一个会话，按 size 把 SCAN 结果切成页缓存起来，翻回已看过的页直接读缓存，
// 翻新页才继续扫。会话按 连接+库+键+类型+每页条数 归并，换键或换条数自然换新会话。
type pagedScan struct {
	owner string
	key   string
	typ   string
	size  int64
	skip  map[string]bool // SCAN 会重复返回，跨批次去重
	cursor uint64
	done   bool
	buf    []string             // 尚未切页的缓冲：hash 是 field,value 交替，set 是成员
	pages  map[int64][]string   // 页号 → 已切好的一页
	next   int64                // 下一个待切页的页号
	updated time.Time
}

const (
	// pagedScanTTL 会话闲置多久回收。
	pagedScanTTL = 10 * time.Minute
	// pagedScanMaxPages 单个会话最多缓存多少页，再多就把最早的页丢掉（翻回去会重新扫）。
	pagedScanMaxPages = 200
	// pagedScanMaxSessions 同时保留的会话数上限。
	pagedScanMaxSessions = 32
)

// pending 缓冲里还有多少条（hash 按 field,value 成对算一条）。
func (p *pagedScan) pending() int64 {
	if p.typ == "hash" {
		return int64(len(p.buf) / 2)
	}
	return int64(len(p.buf))
}

// take 从缓冲头部取走 n 条。
func (p *pagedScan) take(n int64) []string {
	k := n
	if p.typ == "hash" {
		k = n * 2
	}
	if int64(len(p.buf)) < k {
		k = int64(len(p.buf))
	}
	out := make([]string, k)
	copy(out, p.buf[:k])
	p.buf = p.buf[k:]
	return out
}

// fillPaged 反复 SCAN 直到缓冲够 need 条，或把键扫完。
func fillPaged(ctx context.Context, c *redis.Client, p *pagedScan, need int64) error {
	const scanCount = 200
	for !p.done && p.pending() < need {
		if err := ctx.Err(); err != nil {
			return err
		}
		var flat []string
		var next uint64
		var err error
		if p.typ == "hash" {
			flat, next, err = c.HScan(ctx, p.key, p.cursor, "", scanCount).Result()
		} else {
			flat, next, err = c.SScan(ctx, p.key, p.cursor, "", scanCount).Result()
		}
		if err != nil {
			return err
		}
		if p.typ == "hash" {
			for i := 0; i+1 < len(flat); i += 2 {
				f := flat[i]
				if p.skip[f] {
					continue
				}
				p.skip[f] = true
				p.buf = append(p.buf, f, flat[i+1])
			}
		} else {
			for _, mem := range flat {
				if p.skip[mem] {
					continue
				}
				p.skip[mem] = true
				p.buf = append(p.buf, mem)
			}
		}
		p.cursor = next
		if next == 0 {
			p.done = true
		}
	}
	return nil
}

// getPagedScan 取会话：sid 归属/键/条数都对得上就复用，否则开新会话。
func (m *Manager) getPagedScan(owner, key, typ string, size int64, sid string) (*pagedScan, string) {
	now := time.Now()
	m.pagedMu.Lock()
	defer m.pagedMu.Unlock()
	for id, p := range m.pagedScans {
		if now.Sub(p.updated) > pagedScanTTL {
			delete(m.pagedScans, id)
		}
	}
	if sid != "" {
		if p, ok := m.pagedScans[sid]; ok && p.owner == owner && p.key == key && p.typ == typ && p.size == size {
			p.updated = now
			return p, sid
		}
	}
	// 会话满了先淘汰最久没用过的
	if len(m.pagedScans) >= pagedScanMaxSessions {
		var oldestID string
		var oldest time.Time
		for id, p := range m.pagedScans {
			if oldestID == "" || p.updated.Before(oldest) {
				oldestID, oldest = id, p.updated
			}
		}
		delete(m.pagedScans, oldestID)
	}
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return nil, ""
	}
	id := hex.EncodeToString(buf)
	p := &pagedScan{
		owner: owner, key: key, typ: typ, size: size,
		skip: map[string]bool{}, pages: map[int64][]string{}, updated: now,
	}
	m.pagedScans[id] = p
	return p, id
}

// loadPage 顺序把第 page 页准备好：已缓存直接返回，新页边扫边切。
// 返回值 hasMore 表示这一页后面还有东西。
func loadPage(ctx context.Context, c *redis.Client, p *pagedScan, page int64) ([]string, bool, error) {
	for p.next <= page {
		if err := fillPaged(ctx, c, p, p.size); err != nil {
			return nil, false, err
		}
		n := p.pending()
		if n > p.size {
			n = p.size
		}
		items := p.take(n)
		p.pages[p.next] = items
		p.next++
		// 缓存页数封顶，超了丢最早的（翻回去会重扫，不影响正确性）
		if int64(len(p.pages)) > pagedScanMaxPages {
			for i := int64(0); i < p.next-pagedScanMaxPages; i++ {
				delete(p.pages, i)
			}
		}
		if n < p.size {
			break // 扫完了，这一页不满
		}
	}
	items, ok := p.pages[page]
	if !ok {
		return nil, false, nil
	}
	hasMore := false
	// hash 的页是 field,value 交替存的，一条占两个元素
	got := int64(len(items))
	if p.typ == "hash" {
		got /= 2
	}
	if got == p.size {
		if nxt, ok := p.pages[page+1]; ok {
			hasMore = len(nxt) > 0
		} else {
			if err := fillPaged(ctx, c, p, 1); err != nil {
				return nil, false, err
			}
			hasMore = p.pending() > 0
		}
	}
	return items, hasMore, nil
}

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

// DatabaseInfo 键空间中的一个库及其键数量。
type DatabaseInfo struct {
	DB   int   `json:"db"`
	Keys int64 `json:"keys"`
}

// Databases 返回实例的库列表（含各自的键数量）。
// 计数来自 INFO keyspace，库总数来自 CONFIG GET databases；CONFIG 被禁用时
// 退化为「最大有键库 + 1」或 16，保证空库也能在树上被选中写入。
func (m *Manager) Databases(ctx context.Context, cfg *conn.ConnConfig) ([]DatabaseInfo, error) {
	info, err := m.Info(ctx, cfg, "keyspace")
	if err != nil {
		return nil, err
	}
	counts := map[int]int64{}
	for k, v := range info {
		if !strings.HasPrefix(k, "db") {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimPrefix(k, "db"))
		if err != nil {
			continue
		}
		var count int64
		for _, part := range strings.Split(v, ",") {
			if strings.HasPrefix(part, "keys=") {
				count, _ = strconv.ParseInt(strings.TrimPrefix(part, "keys="), 10, 64)
			}
		}
		counts[idx] = count
	}

	total := 0
	if v, err := m.Exec(ctx, cfg, []string{"CONFIG", "GET", "databases"}); err == nil {
		// CONFIG GET databases 的结果形态随协议版本变化：
		// [key, value]、map[string]string、map[string]any 都见过，value 可能是 []byte
		var raw any
		switch t := v.(type) {
		case []any:
			if len(t) == 2 {
				raw = t[1]
			}
		case map[string]any:
			raw = t["databases"]
		case map[string]string:
			raw = t["databases"]
		}
		var text string
		switch t := raw.(type) {
		case string:
			text = t
		case []byte:
			text = string(t)
		default:
			if raw != nil {
				text = fmt.Sprint(raw)
			}
		}
		if n, err := strconv.Atoi(strings.TrimSpace(text)); err == nil && n > 0 {
			total = n
		}
	}
	// CONFIG 被禁用或解析不出时，按常见默认值 16 起步
	if total == 0 {
		total = 16
	}
	for idx := range counts {
		if idx+1 > total {
			total = idx + 1
		}
	}

	out := make([]DatabaseInfo, 0, total)
	for i := 0; i < total; i++ {
		out = append(out, DatabaseInfo{DB: i, Keys: counts[i]})
	}
	return out, nil
}

// Keys 使用 SCAN 游标返回匹配 pattern 的键列表（截断至 limit 个），可按类型过滤。
func (m *Manager) Keys(ctx context.Context, cfg *conn.ConnConfig, pattern, typeFilter string, limit int) ([]string, error) {
	c := m.getClient(cfg)
	var keys []string
	iter := c.Scan(ctx, 0, pattern, 500).Iterator()
	for iter.Next(ctx) {
		key := iter.Val()
		if typeFilter != "" {
			typ, err := c.Type(ctx, key).Result()
			if err != nil {
				continue
			}
			if typ != typeFilter {
				continue
			}
		}
		keys = append(keys, key)
		if limit > 0 && len(keys) >= limit {
			break
		}
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// Size 返回键的成员数/长度（按类型）。
func (m *Manager) Size(ctx context.Context, cfg *conn.ConnConfig, key string) (int64, error) {
	c := m.getClient(cfg)
	typ, err := c.Type(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	switch typ {
	case "string":
		return c.StrLen(ctx, key).Result()
	case "hash":
		return c.HLen(ctx, key).Result()
	case "list":
		return c.LLen(ctx, key).Result()
	case "set":
		return c.SCard(ctx, key).Result()
	case "zset":
		return c.ZCard(ctx, key).Result()
	case "stream":
		return c.XLen(ctx, key).Result()
	}
	return 0, nil
}

// Rename 重命名键。
func (m *Manager) Rename(ctx context.Context, cfg *conn.ConnConfig, oldKey, newKey string) error {
	c := m.getClient(cfg)
	err := c.Rename(ctx, oldKey, newKey).Err()
	if err == nil {
		owner := ownerOf(cfg)
		m.invalidate(owner, oldKey)
		m.invalidate(owner, newKey)
	}
	return err
}

// Get 返回键的类型、TTL 与按类型解析的值。
// string 用 ByteOffset+MaxString 分块；集合类用 Page/PageSize 分页，hash/set 额外走 Cursor。
func (m *Manager) Get(
	ctx context.Context,
	cfg *conn.ConnConfig,
	key string,
	opt GetOptions,
) (*KeyValue, error) {
	opt = opt.normalized()
	maxString, offset := opt.MaxString, opt.ByteOffset
	page, size := opt.Page, opt.PageSize
	c := m.getClient(cfg)
	typ, err := c.Type(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	ttl, err := c.TTL(ctx, key).Result()
	if err != nil {
		return nil, err
	}

	// go-redis 对「无过期时间」返回 -1ns 这类小于 1 秒的负值，
	// 直接除以 time.Second 会变成 0，这里归一化成 -1（永不过期）。
	ttlSec := int64(ttl / time.Second)
	if ttl < 0 {
		ttlSec = -1
	}
	kv := &KeyValue{Key: key, Type: typ, TTL: ttlSec}

	switch typ {
	case "string":
		n, err := c.StrLen(ctx, key).Result()
		if err != nil {
			return kv, err
		}
		kv.Size = n
		if offset > 0 || n > maxString {
			// 分块读取：只取 [offset, offset+maxString) 这一段
			chunk, gerr := c.GetRange(ctx, key, offset, offset+maxString-1).Result()
			if gerr != nil {
				return kv, gerr
			}
			kv.Value = chunk
			kv.Offset = offset
			// 后面还有内容才算被截断
			kv.Truncated = offset+int64(len(chunk)) < n
		} else {
			kv.Value, err = c.Get(ctx, key).Result()
		}
	case "hash", "set":
		var total int64
		if typ == "hash" {
			total, err = c.HLen(ctx, key).Result()
		} else {
			total, err = c.SCard(ctx, key).Result()
		}
		if err != nil {
			return kv, err
		}
		kv.Size = total
		kv.Page, kv.PageSize = page, size
		// 优先用整体快照：翻页是切片，任意页都是 O(1)；
		// 键太大（超单键上限）或扫描出错时才退回按页扫。
		snap, serr := m.snapshotFor(ctx, cfg, key, typ)
		if serr != nil {
			return kv, serr
		}
		if snap != nil {
			kv.Size = snap.total
			items, hasMore := snap.slice(page, size)
			kv.HasMore = hasMore
			kv.HasPrev = page > 0
			kv.Truncated = hasMore
			kv.Cached = true
			if typ == "hash" {
				fields := make(map[string]string, len(items)/2)
				for i := 0; i+1 < len(items); i += 2 {
					fields[items[i]] = items[i+1]
				}
				kv.Value = fields
			} else {
				out := make([]string, len(items))
				copy(out, items)
				kv.Value = out
			}
			return kv, nil
		}
		// hash/set 没有下标，用整表分页会话：翻回看过的页读缓存，翻新页才继续 SCAN
		ps, sid := m.getPagedScan(ownerOf(cfg), key, typ, size, opt.SID)
		kv.SID = sid
		items, hasMore, err := loadPage(ctx, c, ps, page)
		if err != nil {
			return kv, err
		}
		kv.Cursor = ps.cursor
		kv.HasMore = hasMore
		kv.HasPrev = page > 0
		kv.Truncated = hasMore
		if typ == "hash" {
			fields := make(map[string]string, len(items)/2)
			for i := 0; i+1 < len(items); i += 2 {
				fields[items[i]] = clipElement(items[i+1])
			}
			kv.Value = fields
		} else {
			out := make([]string, 0, len(items))
			for _, member := range items {
				out = append(out, clipElement(member))
			}
			kv.Value = out
		}
	case "list":
		total, err := c.LLen(ctx, key).Result()
		if err != nil {
			return kv, err
		}
		kv.Size = total
		kv.Page, kv.PageSize = page, size
		start := page * size
		items, err := c.LRange(ctx, key, start, start+size-1).Result()
		if err != nil {
			return kv, err
		}
		for i := range items {
			items[i] = clipElement(items[i])
		}
		kv.Value = items
		kv.HasMore = start+int64(len(items)) < total
		kv.Truncated = kv.HasMore
	case "zset":
		total, err := c.ZCard(ctx, key).Result()
		if err != nil {
			return kv, err
		}
		kv.Size = total
		kv.Page, kv.PageSize = page, size
		start := page * size
		zs, err := c.ZRangeWithScores(ctx, key, start, start+size-1).Result()
		if err != nil {
			return kv, err
		}
		members := make([]ZMember, 0, len(zs))
		for _, z := range zs {
			member, _ := z.Member.(string)
			members = append(members, ZMember{Member: clipElement(member), Score: z.Score})
		}
		kv.Value = members
		kv.HasMore = start+int64(len(members)) < total
		kv.Truncated = kv.HasMore
	case "stream":
		total, err := c.XLen(ctx, key).Result()
		if err != nil {
			return kv, err
		}
		kv.Size = total
		kv.Page, kv.PageSize = page, size
		start := page * size
		xs, err := c.XRangeN(ctx, key, "-", "+", start+size).Result()
		if err != nil {
			return kv, err
		}
		if start < int64(len(xs)) {
			xs = xs[start:]
		} else {
			xs = nil
		}
		items := make([]map[string]any, 0, len(xs))
		for _, x := range xs {
			items = append(items, map[string]any{"id": x.ID, "values": x.Values})
		}
		kv.Value = items
		kv.HasMore = start+int64(len(items)) < total
		kv.Truncated = kv.HasMore
	case "none":
		kv.TTL = -2
	default:
		kv.Value = nil
	}
	return kv, err
}

// SearchOptions 集合值搜索参数。
// Redis 没有值索引，只能把元素逐个取出来做子串匹配，所以必须带扫描预算。
type SearchOptions struct {
	Keyword string `json:"keyword"`
	Limit   int    `json:"limit"`   // 命中上限，默认 200
	MaxScan int    `json:"maxScan"` // 最多扫描多少个元素，默认 5000
}

// SearchHit 一条命中记录。
type SearchHit struct {
	Index  int64    `json:"index"`            // list 下标（从 1 开始），hash/set 为扫描序号
	Field  string   `json:"field,omitempty"`  // hash 字段名
	Member string   `json:"member,omitempty"` // set/zset 成员
	Score  *float64 `json:"score,omitempty"`  // zset 分数
	Value  string   `json:"value"`
}

// SearchResult 值搜索结果。
type SearchResult struct {
	Type      string      `json:"type"`
	Keyword   string      `json:"keyword"`
	Total     int64       `json:"total"`     // 键里共有多少条
	Scanned   int         `json:"scanned"`   // 本次实际扫了多少条
	Hits      []SearchHit `json:"hits"`      // 命中记录
	Truncated bool        `json:"truncated"` // 扫描预算用尽，结果可能不全
	ElapsedMs int64       `json:"elapsedMs"`
}

// Search 在键的值里做子串匹配（字段名/成员名/值都参与，忽略大小写）。
// 命中数或扫描量到上限就提前返回，用 Truncated 告诉前端结果不全。
func (m *Manager) Search(
	ctx context.Context,
	cfg *conn.ConnConfig,
	key string,
	opt SearchOptions,
) (*SearchResult, error) {
	started := time.Now()
	if opt.Limit <= 0 {
		opt.Limit = 200
	}
	if opt.Limit > 1000 {
		opt.Limit = 1000
	}
	if opt.MaxScan <= 0 {
		opt.MaxScan = 5000
	}
	if opt.MaxScan > 200000 {
		opt.MaxScan = 200000
	}
	kw := strings.ToLower(strings.TrimSpace(opt.Keyword))

	c := m.getClient(cfg)
	typ, err := c.Type(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	res := &SearchResult{Type: typ, Keyword: opt.Keyword, Hits: []SearchHit{}}
	if kw == "" {
		return res, nil
	}
	match := func(s string) bool {
		return strings.Contains(strings.ToLower(s), kw)
	}
	const chunk = 500

	switch typ {
	case "string":
		n, _ := c.StrLen(ctx, key).Result()
		res.Total = n
		limit := n
		if limit > 8<<20 {
			limit = 8 << 20
		}
		s, err := c.GetRange(ctx, key, 0, limit-1).Result()
		if err != nil {
			return nil, err
		}
		res.Scanned = 1
		res.Truncated = n > limit
		if match(s) {
			res.Hits = append(res.Hits, SearchHit{Index: 1, Value: clipElement(s)})
		}
	case "list":
		total, err := c.LLen(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		res.Total = total
		for start := int64(0); start < total && res.Scanned < opt.MaxScan && len(res.Hits) < opt.Limit; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			items, err := c.LRange(ctx, key, start, start+chunk-1).Result()
			if err != nil {
				return nil, err
			}
			if len(items) == 0 {
				break
			}
			for i, it := range items {
				res.Scanned++
				if match(it) {
					res.Hits = append(res.Hits, SearchHit{Index: start + int64(i) + 1, Value: clipElement(it)})
					if len(res.Hits) >= opt.Limit {
						break
					}
				}
			}
			start += int64(len(items))
			if int64(len(items)) < chunk {
				break
			}
		}
	case "zset":
		total, err := c.ZCard(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		res.Total = total
		for start := int64(0); start < total && res.Scanned < opt.MaxScan && len(res.Hits) < opt.Limit; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			zs, err := c.ZRangeWithScores(ctx, key, start, start+chunk-1).Result()
			if err != nil {
				return nil, err
			}
			if len(zs) == 0 {
				break
			}
			for i, z := range zs {
				res.Scanned++
				member, _ := z.Member.(string)
				if match(member) {
					score := z.Score
					res.Hits = append(res.Hits, SearchHit{
						Index:  start + int64(i) + 1,
						Member: clipElement(member),
						Score:  &score,
						Value:  clipElement(member),
					})
					if len(res.Hits) >= opt.Limit {
						break
					}
				}
			}
			start += int64(len(zs))
			if int64(len(zs)) < chunk {
				break
			}
		}
	case "hash", "set":
		if typ == "hash" {
			res.Total, _ = c.HLen(ctx, key).Result()
		} else {
			res.Total, _ = c.SCard(ctx, key).Result()
		}
		var cursor uint64
		for res.Scanned < opt.MaxScan && len(res.Hits) < opt.Limit {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var items []string
			var next uint64
			if typ == "hash" {
				items, next, err = c.HScan(ctx, key, cursor, "", chunk).Result()
			} else {
				items, next, err = c.SScan(ctx, key, cursor, "", chunk).Result()
			}
			if err != nil {
				return nil, err
			}
			if typ == "hash" {
				for i := 0; i+1 < len(items); i += 2 {
					res.Scanned++
					if match(items[i]) || match(items[i+1]) {
						res.Hits = append(res.Hits, SearchHit{
							Index: int64(res.Scanned), Field: items[i], Value: clipElement(items[i+1]),
						})
						if len(res.Hits) >= opt.Limit {
							break
						}
					}
				}
			} else {
				for _, m := range items {
					res.Scanned++
					if match(m) {
						res.Hits = append(res.Hits, SearchHit{
							Index: int64(res.Scanned), Member: clipElement(m), Value: clipElement(m),
						})
						if len(res.Hits) >= opt.Limit {
							break
						}
					}
				}
			}
			cursor = next
			if cursor == 0 {
				break
			}
		}
	default:
		return nil, fmt.Errorf("类型 %s 暂不支持值搜索", typ)
	}

	// 预算用尽且键里还有没扫到的部分，才算结果不全
	res.Truncated = res.Scanned >= opt.MaxScan && int64(res.Scanned) < res.Total
	res.ElapsedMs = time.Since(started).Milliseconds()
	return res, nil
}

// Exec 执行任意命令，args 为命令及参数。
func (m *Manager) Exec(ctx context.Context, cfg *conn.ConnConfig, args []string) (any, error) {
	if len(args) == 0 {
		return nil, nil
	}
	c := m.getClient(cfg)
	cmdArgs := make([]any, len(args))
	for i, a := range args {
		cmdArgs[i] = a
	}
	res, err := c.Do(ctx, cmdArgs...).Result()
	// 「键/字段不存在」不是执行失败：GET 空键、ZSCORE 空成员都会返回 redis.Nil，
	// 当成 null 结果交给前端，别让它变成 500。
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	// 控制台敲的写命令同样要作废快照，否则页面还显示旧数据
	if err == nil {
		m.invalidateByCommand(cfg, args)
	}
	return res, err
}

// 会改动数据的命令：命中就把相关键的快照丢掉。
// 只列常用的，宁可多清（清早了大不了重扫一遍），不要漏清。
var writeCommands = map[string]bool{
	"SET": true, "SETNX": true, "SETEX": true, "PSETEX": true, "MSET": true, "MSETNX": true,
	"APPEND": true, "SETRANGE": true, "GETSET": true, "GETDEL": true, "GETEX": true,
	"INCR": true, "DECR": true, "INCRBY": true, "DECRBY": true, "INCRBYFLOAT": true,
	"HSET": true, "HSETNX": true, "HMSET": true, "HDEL": true, "HINCRBY": true,
	"HINCRBYFLOAT": true, "HRANDFIELD": false,
	"LPUSH": true, "RPUSH": true, "LPUSHX": true, "RPUSHX": true, "LPOP": true, "RPOP": true,
	"LSET": true, "LINSERT": true, "LREM": true, "LTRIM": true, "RPOPLPUSH": true,
	"LMOVE": true, "BLPOP": true, "BRPOP": true,
	"SADD": true, "SREM": true, "SPOP": true, "SMOVE": true, "SINTERSTORE": true,
	"SUNIONSTORE": true, "SDIFFSTORE": true,
	"ZADD": true, "ZREM": true, "ZINCRBY": true, "ZPOPMIN": true, "ZPOPMAX": true,
	"ZREMRANGEBYRANK": true, "ZREMRANGEBYSCORE": true, "ZREMRANGEBYLEX": true,
	"ZUNIONSTORE": true, "ZINTERSTORE": true, "ZDIFFSTORE": true,
	"XADD": true, "XDEL": true, "XTRIM": true,
	"DEL": true, "UNLINK": true, "RENAME": true, "RENAMENX": true, "RESTORE": true,
	"EXPIRE": true, "PEXPIRE": true, "EXPIREAT": true, "PERSIST": true,
}

// invalidateByCommand 按命令名与首个参数清快照；FLUSH 类整库清。
func (m *Manager) invalidateByCommand(cfg *conn.ConnConfig, args []string) {
	name := strings.ToUpper(args[0])
	switch name {
	case "FLUSHDB", "FLUSHALL", "SWAPDB":
		m.invalidateOwner(ownerOf(cfg))
		return
	}
	if !writeCommands[name] {
		return
	}
	owner := ownerOf(cfg)
	// 双键命令（RENAME、SMOVE、LMOVE 等）两个键都要清
	for _, k := range args[1:] {
		m.invalidate(owner, k)
		if name != "RENAME" && name != "RENAMENX" && name != "SMOVE" && name != "LMOVE" && name != "RPOPLPUSH" {
			break
		}
	}
}

// ClearCache 清掉这个连接下所有库的分页会话与快照。
// 点「刷新」时调，让用户明确知道「现在看到的就是 Redis 里的现状」。
func (m *Manager) ClearCache(cfg *conn.ConnConfig) {
	prefix := cfg.ID + "#"
	m.pagedMu.Lock()
	for id, p := range m.pagedScans {
		if strings.HasPrefix(p.owner, prefix) {
			delete(m.pagedScans, id)
		}
	}
	m.pagedMu.Unlock()
	m.snaps.clearPrefix(prefix)
}

// Delete 删除键。
func (m *Manager) Delete(ctx context.Context, cfg *conn.ConnConfig, key string) (int64, error) {
	c := m.getClient(cfg)
	n, err := c.Del(ctx, key).Result()
	if err == nil {
		m.invalidate(ownerOf(cfg), key)
	}
	return n, err
}

// ElementRef 指定集合里的某一个元素。
type ElementRef struct {
	Type   string `json:"type"`
	Index  int64  `json:"index"`  // list 用：元素下标（从 0 开始）
	Field  string `json:"field"`  // hash 用：字段名
	Member string `json:"member"` // set/zset 用：成员值
}

// ElementValue 单个元素的完整内容。
type ElementValue struct {
	Value     string `json:"value"`
	Size      int64  `json:"size"`      // 真实字节数；truncated 时大于已返回长度
	Truncated bool   `json:"truncated"` // 超过 MaxElementReadBytes，只返回前缀
}

// GetElement 读集合里单个元素的**完整**值。
// 列表视图为了控制传输量把每个元素裁到 64 KB，编辑时必须回读原值，
// 否则一保存就把截断内容写回了 Redis。
func (m *Manager) GetElement(ctx context.Context, cfg *conn.ConnConfig, key string, ref ElementRef) (ElementValue, error) {
	var out ElementValue
	c := m.getClient(cfg)
	actual, err := c.Type(ctx, key).Result()
	if err != nil {
		return out, err
	}
	if actual == "none" {
		return out, fmt.Errorf("键不存在或已过期")
	}
	if actual != ref.Type {
		return out, fmt.Errorf("键类型已变为 %s，请刷新后重试", actual)
	}

	var raw string
	switch ref.Type {
	case "list":
		raw, err = c.LIndex(ctx, key, ref.Index).Result()
	case "hash":
		raw, err = c.HGet(ctx, key, ref.Field).Result()
	case "set":
		// set 没有下标，只能扫成员找原值；命中不了就是已被删掉
		var members []string
		members, err = c.SMembers(ctx, key).Result()
		if err == nil {
			found := false
			for _, s := range members {
				if s == ref.Member {
					raw, found = s, true
					break
				}
			}
			if !found {
				return out, fmt.Errorf("成员已不存在，请刷新后重试")
			}
		}
	case "zset":
		raw = ref.Member
	default:
		return out, fmt.Errorf("类型 %s 暂不支持逐条读取", ref.Type)
	}
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return out, fmt.Errorf("这一条已不存在，请刷新后重试")
		}
		return out, err
	}

	out.Size = int64(len(raw))
	if out.Size > MaxElementReadBytes {
		cut := MaxElementReadBytes
		for cut > 0 && (raw[cut]&0xC0) == 0x80 {
			cut--
		}
		out.Value = raw[:cut]
		out.Truncated = true
		return out, nil
	}
	out.Value = raw
	return out, nil
}

// ElementEdit 描述一次「改集合里单个元素」的请求。
type ElementEdit struct {
	Type   string  `json:"type"`
	Index  int64   `json:"index"`  // list 用：元素下标（从 0 开始）
	Field  string  `json:"field"`  // hash 用：字段名
	Member string  `json:"member"` // set/zset 用：原成员值
	Value  string  `json:"value"`  // 新值（zset 为成员）
	Score  float64 `json:"score"`  // zset 用
}

// SetElement 就地修改集合里的一个元素，保持键本身与 TTL 不变。
//   - list：LSET 按下标覆盖
//   - hash：HSET 覆盖字段
//   - set ：成员改名需要 SREM 旧值 + SADD 新值（同一个事务里做）
//   - zset：成员改名/改分同样 ZREM + ZADD
func (m *Manager) SetElement(ctx context.Context, cfg *conn.ConnConfig, key string, e ElementEdit) error {
	c := m.getClient(cfg)
	actual, err := c.Type(ctx, key).Result()
	if err != nil {
		return err
	}
	if actual == "none" {
		return fmt.Errorf("键不存在或已过期")
	}
	if actual != e.Type {
		return fmt.Errorf("键类型已变为 %s，请刷新后重试", actual)
	}
	var werr error
	switch e.Type {
	case "list":
		werr = c.LSet(ctx, key, e.Index, e.Value).Err()
	case "hash":
		werr = c.HSet(ctx, key, e.Field, e.Value).Err()
	case "set":
		if e.Value == e.Member {
			return nil
		}
		_, werr = c.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.SRem(ctx, key, e.Member)
			p.SAdd(ctx, key, e.Value)
			return nil
		})
	case "zset":
		_, werr = c.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.ZRem(ctx, key, e.Member)
			p.ZAdd(ctx, key, redis.Z{Score: e.Score, Member: e.Value})
			return nil
		})
	default:
		return fmt.Errorf("类型 %s 暂不支持逐条编辑", e.Type)
	}
	if werr == nil {
		m.invalidate(ownerOf(cfg), key)
	}
	return werr
}

// RenameHashField 给 hash 的字段改名，返回搬迁的值的字节数。
// Redis 没有 HRENAME：服务端 HGET 全值 → HSET 新字段 → HDEL 旧字段，值不经过 HTTP，
// 因此单条多大都能改；先写后删，中途失败最坏留下一个副本，不会丢数据。
func (m *Manager) RenameHashField(ctx context.Context, cfg *conn.ConnConfig, key, field, newField string) (int64, error) {
	if strings.TrimSpace(newField) == "" {
		return 0, fmt.Errorf("新字段名不能为空")
	}
	if field == newField {
		return 0, nil
	}
	c := m.getClient(cfg)
	actual, err := c.Type(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if actual == "none" {
		return 0, fmt.Errorf("键不存在或已过期")
	}
	if actual != "hash" {
		return 0, fmt.Errorf("键类型已变为 %s，请刷新后重试", actual)
	}
	val, err := c.HGet(ctx, key, field).Result()
	if err == redis.Nil {
		return 0, fmt.Errorf("字段 %s 不存在，可能已被他人修改", field)
	}
	if err != nil {
		return 0, err
	}
	_, err = c.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.HSet(ctx, key, newField, val)
		p.HDel(ctx, key, field)
		return nil
	})
	if err != nil {
		return 0, err
	}
	m.invalidate(ownerOf(cfg), key)
	return int64(len(val)), nil
}

// Expire 设置键的 TTL（秒），ttl<=0 表示移除过期时间。
func (m *Manager) Expire(ctx context.Context, cfg *conn.ConnConfig, key string, ttl int64) error {
	c := m.getClient(cfg)
	if ttl <= 0 {
		return c.Persist(ctx, key).Err()
	}
	return c.Expire(ctx, key, time.Duration(ttl)*time.Second).Err()
}

// SetValue 按类型覆盖写入键值。
func (m *Manager) SetValue(ctx context.Context, cfg *conn.ConnConfig, key, typ string, value any) (err error) {
	c := m.getClient(cfg)
	// 覆盖写之后快照必须作废，否则列表还显示旧内容
	defer func() {
		if err == nil {
			m.invalidate(ownerOf(cfg), key)
		}
	}()
	// 类型变了（新建时选了别的类型，或在 string/hash 之间切换）要先删，
	// 否则 Redis 会以 WRONGTYPE 拒绝写入。
	if existType, err := c.Type(ctx, key).Result(); err == nil && existType != "none" && existType != typ {
		if err := c.Del(ctx, key).Err(); err != nil {
			return err
		}
	}
	switch typ {
	case "string":
		// 值既可能本来就是字符串（前端原样提交），也可能是对象（旧调用方），
		// 后者按 JSON 编码写入，避免 fmt.Sprint 把 map 打成人不可逆的形式。
		var s string
		switch v := value.(type) {
		case string:
			s = v
		case nil:
			s = ""
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			s = string(b)
		}
		// KEEPTTL：改值不应把原来的过期时间悄悄清成永久
		return c.SetArgs(ctx, key, s, redis.SetArgs{KeepTTL: true}).Err()
	case "hash":
		fields, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("redis: hash 值类型错误")
		}
		// 界面是「整表覆盖」，先删再写，保证被移除的字段真的消失
		if err := c.Del(ctx, key).Err(); err != nil {
			return err
		}
		if len(fields) == 0 {
			return nil
		}
		return c.HSet(ctx, key, fields).Err()
	case "list":
		items, ok := value.([]any)
		if !ok {
			return fmt.Errorf("redis: list 值类型错误")
		}
		if err := c.Del(ctx, key).Err(); err != nil {
			return err
		}
		return c.RPush(ctx, key, items...).Err()
	case "set":
		items, ok := value.([]any)
		if !ok {
			return fmt.Errorf("redis: set 值类型错误")
		}
		if err := c.Del(ctx, key).Err(); err != nil {
			return err
		}
		return c.SAdd(ctx, key, items...).Err()
	case "zset":
		items, ok := value.([]any)
		if !ok {
			return fmt.Errorf("redis: zset 值类型错误")
		}
		if err := c.Del(ctx, key).Err(); err != nil {
			return err
		}
		zs := make([]redis.Z, 0, len(items))
		for _, it := range items {
			mm, ok := it.(map[string]any)
			if !ok {
				continue
			}
			member, _ := mm["member"].(string)
			score, _ := mm["score"].(float64)
			zs = append(zs, redis.Z{Member: member, Score: score})
		}
		return c.ZAdd(ctx, key, zs...).Err()
	}
	return fmt.Errorf("redis: 不支持的类型 %s", typ)
}

// Info 返回解析后的 INFO 结果（section 为空则全部）。
func (m *Manager) Info(ctx context.Context, cfg *conn.ConnConfig, section string) (map[string]string, error) {
	c := m.getClient(cfg)
	var info string
	var err error
	if section != "" {
		info, err = c.Info(ctx, section).Result()
	} else {
		info, err = c.Info(ctx).Result()
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(info, "\r\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kv := strings.SplitN(line, ":", 2)
		if len(kv) == 2 {
			out[kv[0]] = kv[1]
		}
	}
	return out, nil
}

// KeyDetail 返回键的编码、内存占用与空闲时间。
func (m *Manager) KeyDetail(ctx context.Context, cfg *conn.ConnConfig, key string) (map[string]any, error) {
	c := m.getClient(cfg)
	encoding, _ := c.ObjectEncoding(ctx, key).Result()
	memory, _ := c.MemoryUsage(ctx, key, 0).Result()
	idle, _ := c.ObjectIdleTime(ctx, key).Result()
	return map[string]any{
		"encoding": encoding,
		"memory":   memory,
		"idle":     int64(idle.Seconds()),
	}, nil
}

// SlowLogEntry 慢查询记录。
type SlowLogEntry struct {
	ID       int64    `json:"id"`
	Time     int64    `json:"time"`     // unix 秒
	Duration int64    `json:"duration"` // 微秒
	Args     []string `json:"args"`
}

// SlowLog 返回最近 count 条慢查询日志。
func (m *Manager) SlowLog(ctx context.Context, cfg *conn.ConnConfig, count int64) ([]SlowLogEntry, error) {
	c := m.getClient(cfg)
	entries, err := c.SlowLogGet(ctx, count).Result()
	if err != nil {
		return nil, err
	}
	out := make([]SlowLogEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, SlowLogEntry{
			ID:       e.ID,
			Time:     e.Time.Unix(),
			Duration: e.Duration.Microseconds(),
			Args:     e.Args,
		})
	}
	return out, nil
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
