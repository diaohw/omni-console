package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/golang-lru/v2/expirable"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"omni-console/engine/internal/conn"
)

// 快照阈值与缓存参数。
// 单键快照按字节封顶：hash/set 动辄几十万条，全量拉进内存要有个硬上限，
// 超了就退回按页扫（pagedScan），保证「大键也不会把引擎吃满」。
const (
	// snapshotMaxBytes 单个键的快照字节上限。
	snapshotMaxBytes int64 = 32 << 20
	// snapshotBudget 所有快照加起来的字节预算，超了按 LRU 淘汰最久没用的。
	snapshotBudget int64 = 256 << 20
	// snapshotMaxEntries 快照条数上限（一个键一份）。
	snapshotMaxEntries = 64
	// snapshotTTL 快照存活时间，到点自动失效，兜住外部改数据的情况。
	snapshotTTL = 60 * time.Second
	// snapshotTooBigTTL 判定「太大」的记号保留多久，避免每次翻页都重新试一遍。
	snapshotTooBigTTL = 30 * time.Second
)

// errSnapshotTooBig 集合超过单键快照上限，本次不缓存。
var errSnapshotTooBig = errors.New("集合过大，跳过整体快照")

// snapshot 一个 hash/set 的全量快照。
// 平铺存 []string 而不是 map[string]string：Go 里小对象多的 map 额外开销很大，
// 平铺切片省内存，按下标切片就能取任意页。
type snapshot struct {
	key   string
	typ   string
	items []string // hash：field,value 交替；set：成员
	total int64    // 条数（hash 是字段数）
	cost  int64    // 估算字节，用于全局预算
	built time.Time
}

// slice 取第 page 页；hasMore 表示后面还有。
func (s *snapshot) slice(page, size int64) ([]string, bool) {
	start := page * size
	per := int64(1)
	if s.typ == "hash" {
		per = 2
	}
	if start >= s.total || start < 0 {
		return nil, false
	}
	from := start * per
	to := start + size
	if to > s.total {
		to = s.total
	}
	out := s.items[from : to*per]
	return out, to < s.total
}

// snapshotStore 快照缓存：expirable.LRU 负责 TTL 与条数，外面自己记字节账。
type snapshotStore struct {
	lru *expirable.LRU[string, *snapshot]
	sf  singleflight.Group // 同一个键并发打开时只扫一遍

	mu     sync.Mutex
	used   int64
	tooBig map[string]time.Time // 太大、跳过缓存的键，带过期时间
}

func newSnapshotStore() *snapshotStore {
	st := &snapshotStore{tooBig: map[string]time.Time{}}
	// 注意：size 是条数上限，字节预算在下面 add/skip 里自己算
	st.lru = expirable.NewLRU[string, *snapshot](snapshotMaxEntries, func(_ string, v *snapshot) {
		st.mu.Lock()
		st.used -= v.cost
		st.mu.Unlock()
	}, snapshotTTL)
	return st
}

// snapshotKey 缓存键：连接+库+类型+键名，换库或换类型都不会串。
func snapshotKey(owner, typ, key string) string {
	return fmt.Sprintf("%s|%s|%s", owner, typ, key)
}

// get 取快照；没有就现场扫一遍并缓存。
// 返回 nil 表示这个键太大、不适合整体缓存，调用方应退回按页扫。
func (m *Manager) snapshotFor(ctx context.Context, cfg *conn.ConnConfig, key, typ string) (*snapshot, error) {
	owner := ownerOf(cfg)
	sk := snapshotKey(owner, typ, key)

	if v, ok := m.snaps.lru.Get(sk); ok {
		return v, nil
	}

	// 刚判定过太大的键，短时间内不再尝试
	m.snaps.mu.Lock()
	if at, ok := m.snaps.tooBig[sk]; ok && time.Since(at) < snapshotTooBigTTL {
		m.snaps.mu.Unlock()
		return nil, nil
	}
	m.snaps.mu.Unlock()

	v, err, _ := m.snaps.sf.Do(sk, func() (any, error) {
		// 等锁期间可能已经被别的请求填好了
		if cached, ok := m.snaps.lru.Get(sk); ok {
			return cached, nil
		}
		snap, err := buildSnapshot(ctx, m.getClient(cfg), key, typ)
		if err != nil {
			if errors.Is(err, errSnapshotTooBig) {
				m.snaps.mu.Lock()
				m.snaps.tooBig[sk] = time.Now()
				m.snaps.mu.Unlock()
				return (*snapshot)(nil), nil
			}
			return (*snapshot)(nil), err
		}
		m.snaps.mu.Lock()
		m.snaps.used += snap.cost
		m.snaps.mu.Unlock()
		m.snaps.lru.Add(sk, snap)
		// 全局字节预算超了就淘汰最久没用的（RemoveOldest 会触发 onEvict 扣账）
		for {
			m.snaps.mu.Lock()
			over := m.snaps.used > snapshotBudget
			m.snaps.mu.Unlock()
			if !over {
				break
			}
			if _, _, ok := m.snaps.lru.RemoveOldest(); !ok {
				break
			}
		}
		return snap, nil
	})
	if err != nil {
		return nil, err
	}
	snap, _ := v.(*snapshot)
	return snap, nil
}

// invalidate 丢掉某个键的快照（写操作后必须调，否则页面会显示旧数据）。
func (m *Manager) invalidate(owner, key string) {
	prefix := owner + "|"
	// 缓存键是 owner|类型|键名，键名里本身可能带 |，所以只按前半段解析
	match := func(full string) bool {
		if len(full) <= len(prefix) || full[:len(prefix)] != prefix {
			return false
		}
		rest := full[len(prefix):]
		i := strings.IndexByte(rest, '|')
		return i >= 0 && rest[i+1:] == key
	}
	for _, k := range m.snaps.lru.Keys() {
		if match(k) {
			m.snaps.lru.Remove(k)
		}
	}
	m.snaps.mu.Lock()
	for k := range m.snaps.tooBig {
		if match(k) {
			delete(m.snaps.tooBig, k)
		}
	}
	m.snaps.mu.Unlock()
}

// clearPrefix 按前缀清空（owner 形如 连接ID#库）。
func (s *snapshotStore) clearPrefix(prefix string) {
	for _, k := range s.lru.Keys() {
		if strings.HasPrefix(k, prefix) {
			s.lru.Remove(k)
		}
	}
	s.mu.Lock()
	for k := range s.tooBig {
		if strings.HasPrefix(k, prefix) {
			delete(s.tooBig, k)
		}
	}
	s.mu.Unlock()
}

// invalidateOwner 丢掉某个连接+库下的所有快照（FLUSHDB、批量写用）。
func (m *Manager) invalidateOwner(owner string) {
	m.snaps.clearPrefix(owner + "|")
}

// buildSnapshot 把一个 hash/set 整体扫进内存，超过上限就放弃。
func buildSnapshot(ctx context.Context, c *redis.Client, key, typ string) (*snapshot, error) {
	const scanCount = 1000
	snap := &snapshot{key: key, typ: typ, built: time.Now()}
	snap.items = make([]string, 0, 1024)
	seen := map[string]struct{}{}
	var cursor uint64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var flat []string
		var next uint64
		var err error
		if typ == "hash" {
			flat, next, err = c.HScan(ctx, key, cursor, "", scanCount).Result()
		} else {
			flat, next, err = c.SScan(ctx, key, cursor, "", scanCount).Result()
		}
		if err != nil {
			return nil, err
		}
		if typ == "hash" {
			for i := 0; i+1 < len(flat); i += 2 {
				f := flat[i]
				if _, dup := seen[f]; dup {
					continue
				}
				seen[f] = struct{}{}
				v := clipElement(flat[i+1])
				snap.items = append(snap.items, f, v)
				snap.cost += int64(len(f)+len(v)) + 48
				snap.total++
			}
		} else {
			for _, mem := range flat {
				if _, dup := seen[mem]; dup {
					continue
				}
				seen[mem] = struct{}{}
				v := clipElement(mem)
				snap.items = append(snap.items, v)
				snap.cost += int64(len(v)) + 24
				snap.total++
			}
		}
		if snap.cost > snapshotMaxBytes {
			return nil, errSnapshotTooBig
		}
		if next == 0 {
			break
		}
		cursor = next
	}
	return snap, nil
}