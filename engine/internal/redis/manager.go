// Package redis 提供 Redis 键值管理与命令执行能力。
package redis

import (
	"context"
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
}

// Manager Redis 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*redis.Client
	tunnel  func(cfg *conn.ConnConfig, target string) (string, error)
}

// NewManager 构造 Redis 管理器。tunnel 为可选 SSH 隧道函数。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{clients: map[string]*redis.Client{}, tunnel: tunnel}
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
func (m *Manager) Get(ctx context.Context, cfg *conn.ConnConfig, key string) (*KeyValue, error) {
	c := m.getClient(cfg)
	typ, err := c.Type(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	ttl, err := c.TTL(ctx, key).Result()
	if err != nil {
		return nil, err
	}

	kv := &KeyValue{Key: key, Type: typ, TTL: int64(ttl / time.Second)}

	switch typ {
	case "string":
		kv.Value, err = c.Get(ctx, key).Result()
	case "hash":
		kv.Value, err = c.HGetAll(ctx, key).Result()
	case "list":
		kv.Value, err = c.LRange(ctx, key, 0, -1).Result()
	case "set":
		kv.Value, err = c.SMembers(ctx, key).Result()
	case "zset":
		var zs []redis.Z
		zs, err = c.ZRangeWithScores(ctx, key, 0, -1).Result()
		if err == nil {
			members := make([]ZMember, 0, len(zs))
			for _, z := range zs {
				members = append(members, ZMember{Member: z.Member.(string), Score: z.Score})
			}
			kv.Value = members
		}
	case "stream":
		var xs []redis.XMessage
		xs, err = c.XRange(ctx, key, "-", "+").Result()
		if err == nil {
			items := make([]map[string]any, 0, len(xs))
			for _, x := range xs {
				items = append(items, map[string]any{"id": x.ID, "values": x.Values})
			}
			kv.Value = items
		}
	case "none":
		kv.TTL = -2
	default:
		kv.Value = nil
	}
	return kv, err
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
	switch typ {
	case "string":
		return c.Set(ctx, key, fmt.Sprint(value), 0).Err()
	case "hash":
		fields, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("redis: hash 值类型错误")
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
