package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"omni-console/engine/internal/conn"
)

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
