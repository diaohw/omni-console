package idle

import (
	"testing"
	"time"
)

func TestRegistrySweep(t *testing.T) {
	r := New()
	closed := map[string]int{}
	mk := func(k string) func() error {
		return func() error {
			closed[k]++
			return nil
		}
	}
	r.SetTimeout(time.Minute)
	r.Track("kafka:1", mk("kafka:1"))
	r.Track("ssh:1", mk("ssh:1"))
	r.Drop("ssh:1") // 调用方自己关了：不该再被回调
	if n := r.Len(); n != 1 {
		t.Fatalf("Drop 后 Len=%d，期望 1", n)
	}

	if keys := r.Sweep(time.Now().Add(30 * time.Second)); len(keys) != 0 {
		t.Fatalf("未到阈值却被回收: %v", keys)
	}
	keys := r.Sweep(time.Now().Add(2 * time.Minute))
	if len(keys) != 1 || keys[0] != "kafka:1" {
		t.Fatalf("超时回收结果=%v，期望 [kafka:1]", keys)
	}
	if closed["kafka:1"] != 1 || closed["ssh:1"] != 0 {
		t.Fatalf("关闭次数=%v，期望 kafka:1 一次、ssh:1 零次", closed)
	}
	if n := r.Len(); n != 0 {
		t.Fatalf("回收后 Len=%d，期望 0", n)
	}

	// 阈值 0 = 关闭自动回收
	r.SetTimeout(0)
	r.Track("redis:1", mk("redis:1"))
	if keys := r.Sweep(time.Now().Add(24 * time.Hour)); len(keys) != 0 {
		t.Fatalf("阈值为 0 时不该回收: %v", keys)
	}
	if closed["redis:1"] != 0 {
		t.Fatalf("阈值为 0 时 close 被调用")
	}
}

func TestTouchExtendsLifetime(t *testing.T) {
	r := New()
	r.SetTimeout(time.Minute)
	r.Track("es:1", func() error { return nil })
	r.Touch("es:1")
	// Touch 之后 50 秒仍不该回收（Track 时刻的距离被刷新了）
	if keys := r.Sweep(time.Now().Add(50 * time.Second)); len(keys) != 0 {
		t.Fatalf("Touch 后提前回收: %v", keys)
	}
}
