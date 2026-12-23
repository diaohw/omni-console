package batchjob

import (
	"context"
	"sync"
	"testing"
	"time"

	"omni-console/engine/internal/conn"
)

func waitTerminal(t *testing.T, m *Manager, jobID string) *Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		job, err := m.Of(jobID)
		if err != nil {
			t.Fatalf("Of(%s): %v", jobID, err)
		}
		if job.FinishedAt != nil {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("任务 %s 未在期限内结束，最后状态 %s", jobID, job.Status)
		}
		time.Sleep(time.Millisecond)
	}
}

func noopPublisher(context.Context, int64, string) error { return nil }

func TestWatchUnsubscribeAndFinishCanRunConcurrently(t *testing.T) {
	m := NewManager()
	release := make(chan struct{})
	job, err := m.Start(&conn.ConnConfig{ID: "conn-1"}, "mqtt", StartRequest{
		Targets: []string{"topic-a"},
		Count:   1,
		Pub: func(context.Context, int64, string) error {
			<-release
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	_, ch, unsub := m.Watch(job.ID)
	if ch == nil {
		t.Fatal("Watch 应返回订阅通道")
	}
	unsub()
	unsub() // 取消订阅必须幂等
	close(release)

	final := waitTerminal(t, m, job.ID)
	if final.Status != "done" {
		t.Fatalf("最终状态 = %q，期望 done", final.Status)
	}

	// 任务结束后再订阅：返回终态快照与已关闭的通道，不会泄漏到 watcher 集合。
	snap, done, unsub2 := m.Watch(job.ID)
	if snap == nil || snap.Status != "done" {
		t.Fatalf("终态 Watch 快照 = %+v", snap)
	}
	if _, ok := <-done; ok {
		t.Fatal("终态 Watch 的通道应已关闭")
	}
	unsub2()
	unsub2()
}

func TestWatchDeliversTerminalSnapshotWhenBufferIsFull(t *testing.T) {
	m := NewManager()
	gate := make(chan struct{})
	first := make(chan struct{}, 1)
	job, err := m.Start(&conn.ConnConfig{ID: "conn-1"}, "mqtt", StartRequest{
		Targets: []string{"topic-a"},
		Count:   20,
		Rate:    1_000_000,
		Pub: func(context.Context, int64, string) error {
			select {
			case first <- struct{}{}:
			default:
			}
			<-gate
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	_, ch, unsub := m.Watch(job.ID)
	defer unsub()
	<-first
	close(gate)
	final := waitTerminal(t, m, job.ID)
	if final.Status != "done" {
		t.Fatalf("最终状态 = %q，期望 done", final.Status)
	}

	// 故意不读取进度直到任务结束：缓冲只有 4 条，最新终态快照必须淘汰旧进度入队。
	var last *Job
	for snap := range ch {
		last = snap
	}
	if last == nil || last.Status != "done" {
		t.Fatalf("通道最后一条快照 = %+v，期望终态 done", last)
	}
}

func TestSweepRemovesOnlyExpiredFinishedJobs(t *testing.T) {
	m := NewManager()
	old := time.Now().Add(-jobKeepAlive - time.Minute)
	fresh := time.Now()
	m.jobs["expired"] = &Job{ID: "expired", Status: "done", FinishedAt: &old}
	m.jobs["fresh"] = &Job{ID: "fresh", Status: "done", FinishedAt: &fresh}
	m.jobs["running"] = &Job{ID: "running", Status: "running"}

	m.sweep()

	if _, ok := m.jobs["expired"]; ok {
		t.Fatal("超过保留期的任务应被清理")
	}
	for _, id := range []string{"fresh", "running"} {
		if _, ok := m.jobs[id]; !ok {
			t.Fatalf("任务 %s 不应被清理", id)
		}
	}
}

func TestSweepConcurrentWithFinish(t *testing.T) {
	for i := 0; i < 100; i++ {
		m := NewManager()
		job := &Job{ID: "job", Status: "running"}
		m.jobs[job.ID] = job
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				m.sweep()
			}
		}()
		finishJob(job, "done", "")
		wg.Wait()
		if job.FinishedAt == nil {
			t.Fatal("finishJob 应设置 FinishedAt")
		}
	}
}

func TestStartValidation(t *testing.T) {
	m := NewManager()
	cfg := &conn.ConnConfig{ID: "conn-1"}
	if _, err := m.Start(cfg, "mqtt", StartRequest{}); err == nil {
		t.Fatal("空目标应被拒绝")
	}
	if _, err := m.Start(cfg, "mqtt", StartRequest{Targets: []string{"a"}, Count: MaxPerTarget + 1, Pub: noopPublisher}); err == nil {
		t.Fatal("超过单目标上限应被拒绝")
	}
	job, err := m.Start(cfg, "mqtt", StartRequest{Targets: []string{"a", "b"}, Count: 1, Pub: noopPublisher})
	if err != nil {
		t.Fatalf("合法参数启动失败: %v", err)
	}
	if final := waitTerminal(t, m, job.ID); final.Status != "done" || final.Sent != 2 {
		t.Fatalf("最终快照 = %+v，期望 done 且 sent=2", final)
	}
}
