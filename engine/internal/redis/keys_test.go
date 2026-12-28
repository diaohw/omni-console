package redis

import (
	"fmt"
	"testing"
)

// TestAppendScannedKeepsLeftover 一批 SCAN 结果大于单页时，多出来的键必须留在
// leftover 里，不能丢 —— 丢了就意味着后面的页永远看不到这些键。
func TestAppendScannedKeepsLeftover(t *testing.T) {
	var leftover []string
	keys, leftover := appendScanned(nil, []string{"a", "b", "c", "d", "e"}, 3, leftover)
	if fmt.Sprint(keys) != "[a b c]" {
		t.Fatalf("本页应是前 3 个，实际 %v", keys)
	}
	if fmt.Sprint(leftover) != "[d e]" {
		t.Fatalf("剩余应是后 2 个，实际 %v", leftover)
	}

	// 第二页：先吃 leftover 再拼新批次
	keys, leftover = appendScanned(nil, leftover, 3, nil)
	keys, leftover = appendScanned(keys, []string{"f"}, 3, leftover)
	if fmt.Sprint(keys) != "[d e f]" {
		t.Fatalf("第二页应补满 3 个，实际 %v", keys)
	}
	if len(leftover) != 0 {
		t.Fatalf("不该有剩余，实际 %v", leftover)
	}
}

// TestKeyScanVisitsEveryKey 36 个键、每页 5 个：翻页必须覆盖全部键，
// 第 8 页之后必须给 0（表示到底）。这正是 D2 的回归点。
func TestKeyScanVisitsEveryKey(t *testing.T) {
	const total = 36
	const count = 5
	all := make([]string, total)
	for i := range all {
		all[i] = fmt.Sprintf("key:%02d", i)
	}

	m := NewManager(nil)
	sess, token := m.getKeyScan("conn1#0", "*", "", count, 0)
	if token == 0 {
		t.Fatal("新会话必须给出非 0 的游标")
	}

	// 模拟一次 SCAN 就返回全部 36 个键（游标走完），这是最容易触发丢键的形态
	keys, leftover := appendScanned(nil, all, count, sess.left)
	sess.left = leftover
	sess.cur = 0
	sess.done = true
	token = m.finishKeyScan(sess, token)
	if token == 0 {
		t.Fatal("还有剩余键时必须继续给游标")
	}

	collected := append([]string{}, keys...)
	for pages := 0; ; pages++ {
		if pages > total {
			t.Fatalf("翻页次数异常（%d），疑似游标不推进", pages)
		}
		s, tok := m.getKeyScan("conn1#0", "*", "", count, token)
		if s != sess || tok != token {
			t.Fatalf("同一游标应复用同一会话，实际 %p/%d vs %p/%d", s, tok, sess, token)
		}
		var page []string
		for len(s.left) > 0 && len(page) < count {
			page = append(page, s.left[0])
			s.left = s.left[1:]
		}
		if len(page) == 0 {
			break
		}
		collected = append(collected, page...)
		token = m.finishKeyScan(s, token)
		if token == 0 {
			break
		}
	}

	if len(collected) != total {
		t.Fatalf("应取到 %d 个键，实际 %d 个：%v", total, len(collected), collected)
	}
	seen := map[string]bool{}
	for _, k := range collected {
		if seen[k] {
			t.Fatalf("键 %q 重复返回", k)
		}
		seen[k] = true
	}
	if len(m.keyScans) != 0 {
		t.Fatalf("取完后会话应被回收，实际还剩 %d 个", len(m.keyScans))
	}
}

// TestKeyScanDoesNotRescanAfterDone 扫完（SCAN 游标回到 0）之后再取页，
// 必须直接返回空、不能再从头扫一遍：否则键会反复重复、永远翻不到底。
func TestKeyScanDoesNotRescanAfterDone(t *testing.T) {
	m := NewManager(nil)
	sess, token := m.getKeyScan("conn1#0", "*", "", 5, 0)
	// 模拟 Redis 里只有 3 个键：一次 SCAN 就扫完
	keys, left := appendScanned(nil, []string{"a", "b", "c"}, 5, nil)
	sess.left = left
	sess.done = true
	if len(keys) != 3 {
		t.Fatalf("应返回 3 个键，实际 %v", keys)
	}
	if next := m.finishKeyScan(sess, token); next != 0 {
		t.Fatalf("扫完且无剩余时必须返回 0，实际 %d", next)
	}
	if len(m.keyScans) != 0 {
		t.Fatalf("扫完的会话应被回收，实际还剩 %d 个", len(m.keyScans))
	}
}

// TestKeyScanResetsOnParamChange 换了 pattern/每页条数后不能复用旧会话的位置，
// 否则会拿着上一次的 SCAN 位置返回不相干的结果。
func TestKeyScanResetsOnParamChange(t *testing.T) {
	m := NewManager(nil)
	s1, tok1 := m.getKeyScan("conn1#0", "user:*", "", 10, 0)
	s1.cur = 999

	if s2, _ := m.getKeyScan("conn1#0", "order:*", "", 10, tok1); s2 == s1 {
		t.Fatal("换了 pattern 必须开新会话")
	}
	if s3, _ := m.getKeyScan("conn1#0", "user:*", "", 50, tok1); s3 == s1 {
		t.Fatal("换了每页条数必须开新会话")
	}
	if s4, _ := m.getKeyScan("conn2#0", "user:*", "", 10, tok1); s4 == s1 {
		t.Fatal("换了连接必须开新会话")
	}
}