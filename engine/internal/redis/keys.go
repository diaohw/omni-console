package redis

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
)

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

// Delete 删除键。
func (m *Manager) Delete(ctx context.Context, cfg *conn.ConnConfig, key string) (int64, error) {
	c := m.getClient(cfg)
	n, err := c.Del(ctx, key).Result()
	if err == nil {
		m.invalidate(ownerOf(cfg), key)
	}
	return n, err
}

// Expire 设置键的 TTL（秒），ttl<=0 表示移除过期时间。
func (m *Manager) Expire(ctx context.Context, cfg *conn.ConnConfig, key string, ttl int64) error {
	c := m.getClient(cfg)
	if ttl <= 0 {
		return c.Persist(ctx, key).Err()
	}
	return c.Expire(ctx, key, time.Duration(ttl)*time.Second).Err()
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
