package idgen

import (
	"sync"
	"testing"
)

func TestNextUniqueAndIncreasing(t *testing.T) {
	g, err := New(1)
	if err != nil {
		t.Fatal(err)
	}

	const n = 5000
	ids := make([]int64, n)
	for i := 0; i < n; i++ {
		id, err := g.Next()
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}

	for i := 1; i < n; i++ {
		if ids[i] <= ids[i-1] {
			t.Fatalf("ID 未递增: ids[%d]=%d <= ids[%d]=%d", i, ids[i], i-1, ids[i-1])
		}
	}
}

func TestConcurrentUnique(t *testing.T) {
	g, err := New(2)
	if err != nil {
		t.Fatal(err)
	}

	const workers, per = 8, 2000
	seen := make(map[int64]struct{}, workers*per)
	var mu sync.Mutex
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				id, err := g.Next()
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if _, dup := seen[id]; dup {
					t.Errorf("重复 ID: %d", id)
				}
				seen[id] = struct{}{}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(seen) != workers*per {
		t.Fatalf("期望 %d 个唯一 ID，实际 %d", workers*per, len(seen))
	}
}

func TestWorkerRange(t *testing.T) {
	if _, err := New(-1); err == nil {
		t.Error("负数 worker 应该报错")
	}
	if _, err := New(1024); err == nil {
		t.Error("超范围 worker 应该报错")
	}
	if _, err := New(1023); err != nil {
		t.Errorf("边界 worker 1023 应该允许: %v", err)
	}
}

func TestTimeOf(t *testing.T) {
	g, _ := New(0)
	id, _ := g.Next()
	if got := TimeOf(id); got.IsZero() {
		t.Fatal("反解时间不应为零值")
	}
}
