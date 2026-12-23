package kafka

import (
	"sync"
	"testing"
	"time"
)

func TestWatchSimUnsubscribeAndFinishCanRunConcurrently(t *testing.T) {
	m := NewManager(nil)
	job := &SimJob{ID: "sim-1", ConnID: "conn-1", Status: "running", Topics: []string{"topic-a"}}
	m.sims[job.ID] = job

	_, ch, unsub := m.WatchSim(job.ID)
	if ch == nil {
		t.Fatal("WatchSim 应返回订阅通道")
	}
	unsub()
	unsub() // 取消订阅必须幂等
	finishJob(job, "done", "")

	// 任务结束后再订阅：返回终态快照与已关闭的通道，不会泄漏到 watcher 集合。
	snap, done, unsub2 := m.WatchSim(job.ID)
	if snap == nil || snap.Status != "done" || snap.FinishedAt == nil {
		t.Fatalf("终态 WatchSim 快照 = %+v", snap)
	}
	if _, ok := <-done; ok {
		t.Fatal("终态 WatchSim 的通道应已关闭")
	}
	unsub2()
	unsub2()
}

func TestWatchSimUnsubscribeRacesWithFinish(t *testing.T) {
	for i := 0; i < 100; i++ {
		m := NewManager(nil)
		job := &SimJob{ID: "sim-1", ConnID: "conn-1", Status: "running"}
		m.sims[job.ID] = job
		// 一个订阅者与结束并发取消，另一个保持订阅直到收到终态。
		_, _, unsub := m.WatchSim(job.ID)
		_, live, liveUnsub := m.WatchSim(job.ID)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			unsub()
		}()
		go func() {
			defer wg.Done()
			finishJob(job, "done", "")
		}()
		wg.Wait()

		// 任务结束会关闭通道；未读完的终态快照也应能正常取出。
		var last *SimJob
		for snap := range live {
			last = snap
		}
		liveUnsub()
		if last == nil || last.Status != "done" {
			t.Fatalf("通道最后一条快照 = %+v，期望终态 done", last)
		}
	}
}

func TestWatchSimDeliversTerminalSnapshotWhenBufferIsFull(t *testing.T) {
	m := NewManager(nil)
	job := &SimJob{ID: "sim-1", ConnID: "conn-1", Status: "running", Topics: []string{"topic-a"}}
	m.sims[job.ID] = job
	_, ch, unsub := m.WatchSim(job.ID)
	defer unsub()

	// 故意不读取进度直到任务结束：缓冲只有 4 条，最新终态快照必须淘汰旧进度入队。
	for i := 0; i < 20; i++ {
		job.progress([]SimTopicResult{{Topic: "topic-a", Sent: uint64(i)}}, uint64(i), 0)
	}
	finishJob(job, "done", "")

	var last *SimJob
	for snap := range ch {
		last = snap
	}
	if last == nil || last.Status != "done" || last.FinishedAt == nil {
		t.Fatalf("通道最后一条快照 = %+v，期望终态 done", last)
	}
}

func TestSweepSimsRemovesOnlyExpiredFinishedJobs(t *testing.T) {
	m := NewManager(nil)
	old := time.Now().Add(-simJobKeepAlive - time.Minute)
	fresh := time.Now()
	m.sims["expired"] = &SimJob{ID: "expired", Status: "done", FinishedAt: &old}
	m.sims["fresh"] = &SimJob{ID: "fresh", Status: "done", FinishedAt: &fresh}
	m.sims["running"] = &SimJob{ID: "running", Status: "running"}

	m.sweepSims()

	if _, ok := m.sims["expired"]; ok {
		t.Fatal("超过保留期的模拟任务应被清理")
	}
	for _, id := range []string{"fresh", "running"} {
		if _, ok := m.sims[id]; !ok {
			t.Fatalf("模拟任务 %s 不应被清理", id)
		}
	}
}

func TestSweepSimsConcurrentWithFinish(t *testing.T) {
	for i := 0; i < 100; i++ {
		m := NewManager(nil)
		job := &SimJob{ID: "sim-1", Status: "running"}
		m.sims[job.ID] = job
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				m.sweepSims()
			}
		}()
		finishJob(job, "done", "")
		wg.Wait()
		if job.FinishedAt == nil {
			t.Fatal("finishJob 应设置 FinishedAt")
		}
	}
}
