// Package redis 提供 Redis 键值管理与命令执行能力。
package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"omni-console/engine/internal/conn"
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

// scanSession hash/set 的分页会话。
// SCAN 的 COUNT 只是提示，每次返回条数不定还可能重复，直接把 cursor 丢给前端会出现
// 「第 3 页不是 41–60」的漂移；这里在服务端把 SCAN 结果缓冲起来，按固定 size 切页，
// 并跨 SCAN 去重，保证每页条数与序号连续。
type scanSession struct {
	owner   string // 连接+库，避免不同连接的同名键串页
	key     string
	typ     string // hash / set
	cursor  uint64
	done    bool            // SCAN 已走完
	skip    map[string]bool // 已经缓冲/返回过的字段或成员，用于去重
	fields  []string        // hash：待返回的 field,value 扁平对
	members []string        // set：待返回的成员
	updated time.Time
}

// pending 缓冲区里还剩多少条。
func (s *scanSession) pending() int64 {
	if s.typ == "hash" {
		return int64(len(s.fields) / 2)
	}
	return int64(len(s.members))
}

// scanSessionTTL 会话闲置多久后回收。
const scanSessionTTL = 5 * time.Minute

// Manager Redis 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*redis.Client
	tunnel  func(cfg *conn.ConnConfig, target string) (string, error)

	scanMu       sync.Mutex
	scanSessions map[string]*scanSession
}

// NewManager 构造 Redis 管理器。tunnel 为可选 SSH 隧道函数。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{
		clients:      map[string]*redis.Client{},
		tunnel:       tunnel,
		scanSessions: map[string]*scanSession{},
	}
}

// ownerOf 拼出会话归属标识（连接 ID + 库），防止不同连接的同名键互相串页。
func ownerOf(cfg *conn.ConnConfig) string {
	return fmt.Sprintf("%s#%s", cfg.ID, cfg.Database)
}

// takeScanSession 取会话：带 token 且归属/键/类型都对得上就复用，否则从头开始。
func (m *Manager) takeScanSession(owner, key, typ, token string) *scanSession {
	if token != "" {
		m.scanMu.Lock()
		if s, ok := m.scanSessions[token]; ok && s.owner == owner && s.key == key && s.typ == typ {
			delete(m.scanSessions, token) // 一次性令牌，避免并发重复消费
			m.scanMu.Unlock()
			return s
		}
		m.scanMu.Unlock()
	}
	return &scanSession{owner: owner, key: key, typ: typ, skip: map[string]bool{}}
}

// putScanSession 存会话并签发令牌，顺带清理过期会话。
func (m *Manager) putScanSession(s *scanSession) string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	token := hex.EncodeToString(buf)
	now := time.Now()
	m.scanMu.Lock()
	defer m.scanMu.Unlock()
	for t, old := range m.scanSessions {
		if now.Sub(old.updated) > scanSessionTTL {
			delete(m.scanSessions, t)
		}
	}
	s.updated = now
	m.scanSessions[token] = s
	return token
}

// fillScan 反复 SCAN 直到缓冲区够 need 条，或 SCAN 走完。
func fillScan(ctx context.Context, c *redis.Client, s *scanSession, need int64) error {
	const scanCount = 200
	for !s.done && s.pending() < need {
		if err := ctx.Err(); err != nil {
			return err
		}
		var flat []string
		var next uint64
		var err error
		if s.typ == "hash" {
			flat, next, err = c.HScan(ctx, s.key, s.cursor, "", scanCount).Result()
		} else {
			flat, next, err = c.SScan(ctx, s.key, s.cursor, "", scanCount).Result()
		}
		if err != nil {
			return err
		}
		if s.typ == "hash" {
			for i := 0; i+1 < len(flat); i += 2 {
				f := flat[i]
				if s.skip[f] {
					continue
				}
				s.skip[f] = true
				s.fields = append(s.fields, f, flat[i+1])
			}
		} else {
			for _, member := range flat {
				if s.skip[member] {
					continue
				}
				s.skip[member] = true
				s.members = append(s.members, member)
			}
		}
		s.cursor = next
		if next == 0 {
			s.done = true
		}
	}
	return nil
}

func (m *Manager) getClient(cfg *conn.ConnConfig) *redis.Client {
	addr := cfg.Address()
	if cfg.SSHHost != "" && m.tunnel != nil {
		if local, err := m.tunnel(cfg, cfg.Address()); err == nil {
			addr = local
		}
	}
	db := 0
	if cfg.Database != "" {
		if n, err := strconv.Atoi(cfg.Database); err == nil {
			db = n
		}
	}
	cacheKey := fmt.Sprintf("%s#%d", cfg.ID, db)
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.clients[cacheKey]
		m.mu.RUnlock()
		if ok {
			return c
		}
	}
	c := redis.NewClient(&redis.Options{
		Addr:     addr,
		Username: cfg.User,
		Password: cfg.Password,
		DB:       db,
	})
	if cfg.ID == "" {
		return c
	}
	// 并发首连可能已写入缓存，复用已有客户端并关掉本次多余的
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[cacheKey]; ok {
		_ = c.Close()
		return existed
	}
	m.clients[cacheKey] = c
	return c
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
	return c.Rename(ctx, oldKey, newKey).Err()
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
		ses := m.takeScanSession(ownerOf(cfg), key, typ, opt.Token)
		if err := fillScan(ctx, c, ses, size); err != nil {
			return kv, err
		}
		if typ == "hash" {
			fields := make(map[string]string, size)
			for int64(len(fields)) < size && len(ses.fields) >= 2 {
				f, v := ses.fields[0], ses.fields[1]
				ses.fields = ses.fields[2:]
				fields[f] = clipElement(v)
			}
			kv.Value = fields
		} else {
			n := int64(len(ses.members))
			if n > size {
				n = size
			}
			items := make([]string, 0, n)
			for _, member := range ses.members[:n] {
				items = append(items, clipElement(member))
			}
			ses.members = ses.members[n:]
			kv.Value = items
		}
		kv.Cursor = ses.cursor
		// 缓冲区还有剩、或 SCAN 没走完，就继续签发令牌
		kv.HasMore = !ses.done || ses.pending() > 0
		if kv.HasMore {
			kv.Token = m.putScanSession(ses)
		}
		kv.Truncated = kv.HasMore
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
	return c.Do(ctx, cmdArgs...).Result()
}

// Delete 删除键。
func (m *Manager) Delete(ctx context.Context, cfg *conn.ConnConfig, key string) (int64, error) {
	c := m.getClient(cfg)
	return c.Del(ctx, key).Result()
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
	switch e.Type {
	case "list":
		return c.LSet(ctx, key, e.Index, e.Value).Err()
	case "hash":
		return c.HSet(ctx, key, e.Field, e.Value).Err()
	case "set":
		if e.Value == e.Member {
			return nil
		}
		_, err := c.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.SRem(ctx, key, e.Member)
			p.SAdd(ctx, key, e.Value)
			return nil
		})
		return err
	case "zset":
		_, err := c.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.ZRem(ctx, key, e.Member)
			p.ZAdd(ctx, key, redis.Z{Score: e.Score, Member: e.Value})
			return nil
		})
		return err
	default:
		return fmt.Errorf("类型 %s 暂不支持逐条编辑", e.Type)
	}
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
func (m *Manager) SetValue(ctx context.Context, cfg *conn.ConnConfig, key, typ string, value any) error {
	c := m.getClient(cfg)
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
