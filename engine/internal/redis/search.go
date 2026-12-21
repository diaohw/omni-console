package redis

import (
	"context"
	"fmt"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
)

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
