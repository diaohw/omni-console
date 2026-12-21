package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/redis/go-redis/v9"
)

// pagedScan hash/set 的整表分页会话。
// SCAN 游标只能单向走，想支持「上一页」就必须在服务端把走过的页留住：
// 首次请求开一个会话，按 size 把 SCAN 结果切成页缓存起来，翻回已看过的页直接读缓存，
// 翻新页才继续扫。会话按 连接+库+键+类型+每页条数 归并，换键或换条数自然换新会话。
type pagedScan struct {
	owner   string
	key     string
	typ     string
	size    int64
	skip    map[string]bool // SCAN 会重复返回，跨批次去重
	cursor  uint64
	done    bool
	buf     []string           // 尚未切页的缓冲：hash 是 field,value 交替，set 是成员
	pages   map[int64][]string // 页号 → 已切好的一页
	next    int64              // 下一个待切页的页号
	updated time.Time
}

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
