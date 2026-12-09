package sqlexec

import (
	"testing"
	"time"
)

// 会话注册表：归属校验、移除与空闲回收。
func TestStreamRegistryLifecycle(t *testing.T) {
	r := newStreamRegistry()
	s := &streamSession{id: r.nextID(), owner: "conn-1", last: time.Now()}
	r.add(s)

	got, err := r.get("conn-1", s.id)
	if err != nil || got != s {
		t.Fatalf("get: err=%v got=%v", err, got)
	}

	// 其它连接不能读取别人的游标
	if _, err := r.get("conn-2", s.id); err != ErrStreamNotFound {
		t.Fatalf("跨连接读取应返回 ErrStreamNotFound，实际 %v", err)
	}

	if removed, ok := r.remove(s.id); !ok || removed != s {
		t.Fatalf("remove 失败")
	}
	if _, err := r.get("conn-1", s.id); err != ErrStreamNotFound {
		t.Fatalf("移除后应不可读")
	}
}

func TestStreamRegistryNextIDUnique(t *testing.T) {
	r := newStreamRegistry()
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := r.nextID()
		if seen[id] {
			t.Fatalf("会话 ID 重复: %s", id)
		}
		seen[id] = true
	}
}

// 空闲超时与已结束的会话都应被回收，并释放连接。
func TestStreamRegistryReap(t *testing.T) {
	r := newStreamRegistry()
	released := 0
	release := func() { released++ }

	idle := &streamSession{id: r.nextID(), owner: "c", last: time.Now().Add(-2 * streamIdleTTL), release: release}
	fresh := &streamSession{id: r.nextID(), owner: "c", last: time.Now(), release: release}
	done := &streamSession{id: r.nextID(), owner: "c", last: time.Now(), done: true, release: release}
	for _, s := range []*streamSession{idle, fresh, done} {
		r.add(s)
	}

	r.reap()

	r.mu.Lock()
	left := len(r.sessions)
	r.mu.Unlock()
	if left != 1 {
		t.Fatalf("回收后应只剩 1 个活跃会话，实际 %d", left)
	}
	if released != 2 {
		t.Fatalf("应释放 2 个会话的连接，实际 %d", released)
	}
	if !idle.closed || !done.closed || fresh.closed {
		t.Fatalf("关闭状态不正确: idle=%v done=%v fresh=%v", idle.closed, done.closed, fresh.closed)
	}

	r.closeAll()
	if released != 3 {
		t.Fatalf("closeAll 应释放剩余会话，累计 %d", released)
	}
}