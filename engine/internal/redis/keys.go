package redis

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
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
	keys, _, err := m.KeysPage(ctx, cfg, pattern, typeFilter, limit, 0)
	return keys, err
}

// KeysPage 是带游标的键扫描：count 为本次最多返回的键数，cursor 为上一页返回的游标
// （0 表示从头开始）。返回的 nextCursor 非 0 表示后面还有数据，前端可继续翻页。
//
// 这里的 cursor 是**服务端分页会话号**，不是原始 SCAN 游标：SCAN 一次返回的批次
// 往往大于单页键数，而游标只能向前，直接用「本批之后」的游标当下一页会丢掉同批
// 剩余项（曾经只有第一页的键可见）。因此把剩余键暂存在会话里，token 稳定不变，
// 前端反复带着它取，直到服务端认定没有剩余。
func (m *Manager) KeysPage(ctx context.Context, cfg *conn.ConnConfig, pattern, typeFilter string, count int, cursor uint64) ([]string, uint64, error) {
	if count <= 0 {
		count = 500
	}
	batch := int64(count)
	if batch < 200 {
		// SCAN 单次 count 太小会退化成大量往返，给个下限
		batch = 200
	}
	c := m.getClient(cfg)
	sess, token := m.getKeyScan(ownerOf(cfg), pattern, typeFilter, count, cursor)

	sess.mu.Lock()
	defer sess.mu.Unlock()

	keys := make([]string, 0, count)
	// 先把上一批没发出去的（已通过类型过滤）补上
	for len(sess.left) > 0 && len(keys) < count {
		keys = append(keys, sess.left[0])
		sess.left = sess.left[1:]
	}
	// done 必须单独记：SCAN 的 cur=0 既表示「从头开始」也表示「扫完了」，
	// 光看 cur 会把扫完的会话当成没开始，从头再扫一遍 → 键反复重复、翻不到底。
	for len(keys) < count && !sess.done {
		found, next, err := c.Scan(ctx, sess.cur, pattern, batch).Result()
		if err != nil {
			return nil, 0, err
		}
		var kept []string
		for _, key := range found {
			if typeFilter != "" {
				typ, terr := c.Type(ctx, key).Result()
				if terr != nil || typ != typeFilter {
					continue
				}
			}
			kept = append(kept, key)
		}
		keys, sess.left = appendScanned(keys, kept, count, sess.left)
		sess.cur = next
		if next == 0 {
			sess.done = true
		}
	}
	return keys, m.finishKeyScan(sess, token), nil
}

// appendScanned 把这一批 SCAN 结果并进当前页：能塞进本页的塞进去，
// 塞不下的追加到 leftover。SCAN 是「一次一批」返回的，单批常常大于单页键数，
// 丢弃剩余项就会让那些键在后面的页里永远看不到。
func appendScanned(keys, batch []string, count int, leftover []string) ([]string, []string) {
	for _, key := range batch {
		if len(keys) < count {
			keys = append(keys, key)
			continue
		}
		leftover = append(leftover, key)
	}
	return keys, leftover
}

// keyScan 是一次键分页的服务端状态。
type keyScan struct {
	mu      sync.Mutex
	owner   string
	pattern string
	typ     string
	count   int
	cur     uint64   // 下一次 SCAN 的起点
	done    bool     // SCAN 已走到 0（cur=0 同时可能是「还没开始」，必须单独标志）
	left    []string // 已通过类型过滤、尚未返回给前端的键
	updated time.Time
}

// getKeyScan 取分页会话：cursor 命中且参数一致就复用，否则从头开一个新会话。
// 会话过期或参数变了必须从头扫，否则会拿着别的 pattern/count 的位置返回错数据。
func (m *Manager) getKeyScan(owner, pattern, typ string, count int, cursor uint64) (*keyScan, uint64) {
	now := time.Now()
	m.keysMu.Lock()
	defer m.keysMu.Unlock()
	for id, s := range m.keyScans {
		if now.Sub(s.updated) > pagedScanTTL {
			delete(m.keyScans, id)
		}
	}
	if cursor != 0 {
		if s, ok := m.keyScans[cursor]; ok && s.owner == owner && s.pattern == pattern && s.typ == typ && s.count == count {
			s.updated = now
			return s, cursor
		}
	}
	if len(m.keyScans) >= pagedScanMaxSessions {
		var oldestID uint64
		var oldest time.Time
		for id, s := range m.keyScans {
			if oldestID == 0 || s.updated.Before(oldest) {
				oldestID, oldest = id, s.updated
			}
		}
		delete(m.keyScans, oldestID)
	}
	// 0 保留给「没有下一页」，会话号从 1 开始
	m.keyScanID++
	id := m.keyScanID
	s := &keyScan{owner: owner, pattern: pattern, typ: typ, count: count, updated: now}
	m.keyScans[id] = s
	return s, id
}

// finishKeyScan 收尾：还有剩余（缓冲未发完或 SCAN 未走完）就保留会话并返回同一个 token，
// 否则删掉会话、返回 0 让前端知道到底了。调用方已持有 sess.mu。
func (m *Manager) finishKeyScan(s *keyScan, token uint64) uint64 {
	m.keysMu.Lock()
	s.updated = time.Now()
	m.keysMu.Unlock()
	if len(s.left) == 0 && s.done {
		m.keysMu.Lock()
		delete(m.keyScans, token)
		m.keysMu.Unlock()
		return 0
	}
	return token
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
