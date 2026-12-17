// Package idle 管理「按连接缓存的长连接」的空闲回收。
//
// 各能力域（Kafka / SSH / SQL / Redis / Mongo / ES / ZooKeeper）把缓存的
// 客户端登记进来，每次使用前 Touch 一次；后台 janitor 定期清理超过阈值的
// 条目并调用登记时给的关闭函数。
//
// 只登记「进程内长期驻留、不随页面卸载释放」的对象；短连接（RabbitMQ
// Management API 等）不需要登记。
package idle

import (
	"context"
	"log"
	"sync"
	"time"
)

// DefaultIdleTimeout 默认空闲回收阈值。15 分钟：比一次正常的排查停顿长，
// 又不至于让关掉的标签长期占着 broker / 数据库连接。
const DefaultIdleTimeout = 15 * time.Minute

type entry struct {
	last  time.Time
	close func() error
}

// Registry 空闲对象登记表。零值不可用，请用 New 或 Default。
type Registry struct {
	mu      sync.Mutex
	items   map[string]*entry
	timeout time.Duration
	// 关闭函数在锁外执行，避免 fsync/网络关闭阻塞其它连接的 Touch
	onClose func(key string)
}

// New 构造登记表，阈值取默认值。
func New() *Registry {
	return &Registry{items: map[string]*entry{}, timeout: DefaultIdleTimeout}
}

// Default 引擎进程内的共享登记表。单例引擎，各能力域共用一份。
var Default = New()

// 包级委托：各能力域直接调用 idle.Touch/Track/Drop，底层共用 Default 登记表。

// Touch 记一次使用。未登记的 key 直接忽略。
func Touch(key string) { Default.Touch(key) }

// Track 登记（或覆盖）一个可回收对象。
func Track(key string, closer func() error) { Default.Track(key, closer) }

// Drop 移除登记（调用方自己已经把对象关掉了）。
func Drop(key string) { Default.Drop(key) }

// SetTimeout 更新空闲阈值。d<=0 表示关闭自动回收（只能靠删除连接/重启释放）。
func (r *Registry) SetTimeout(d time.Duration) {
	r.mu.Lock()
	r.timeout = d
	r.mu.Unlock()
}

// Timeout 返回当前阈值。
func (r *Registry) Timeout() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.timeout
}

// Track 登记（或覆盖）一个可回收对象。key 约定为 "域:连接ID"。
// closer 在空闲超时后被调用一次，之后条目移除。
func (r *Registry) Track(key string, closer func() error) {
	if key == "" || closer == nil {
		return
	}
	r.mu.Lock()
	r.items[key] = &entry{last: time.Now(), close: closer}
	r.mu.Unlock()
}

// Touch 记一次使用。未登记的 key 直接忽略（例如 ID 为空的临时连接）。
func (r *Registry) Touch(key string) {
	if key == "" {
		return
	}
	r.mu.Lock()
	if e, ok := r.items[key]; ok {
		e.last = time.Now()
	}
	r.mu.Unlock()
}

// Drop 移除登记（调用方自己已经把对象关掉了，典型是 Invalidate）。
func (r *Registry) Drop(key string) {
	if key == "" {
		return
	}
	r.mu.Lock()
	delete(r.items, key)
	r.mu.Unlock()
}

// Len 返回当前登记数量（用于设置页/诊断展示）。
func (r *Registry) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items)
}

// Sweep 清理一次超时条目，返回被回收的 key。主要给测试和手动触发用。
func (r *Registry) Sweep(now time.Time) []string {
	r.mu.Lock()
	timeout := r.timeout
	var expired []*entry
	var keys []string
	if timeout > 0 {
		for k, e := range r.items {
			if now.Sub(e.last) >= timeout {
				expired = append(expired, e)
				keys = append(keys, k)
				delete(r.items, k)
			}
		}
	}
	r.mu.Unlock()

	for i, e := range expired {
		if err := e.close(); err != nil {
			log.Printf("[idle] 回收 %s 失败: %v", keys[i], err)
			continue
		}
		log.Printf("[idle] 已回收空闲连接 %s（超过 %s 未使用）", keys[i], timeout)
		if r.onClose != nil {
			r.onClose(keys[i])
		}
	}
	return keys
}

// Run 启动后台巡检，直到 ctx 结束。interval 建议 30s：粒度足够细，
// 又不会为大量登记项带来明显开销。
func (r *Registry) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			r.Sweep(now)
		}
	}
}
