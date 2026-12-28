package redis

import (
	"testing"
	"time"

	"omni-console/engine/internal/conn"
)

// ClearCache 只清这个连接下的快照与分页会话，别的连接不受影响。
func TestClearCacheScopedToConnection(t *testing.T) {
	m := NewManager(nil)

	m.pagedScans["s1"] = &pagedScan{owner: "conn1#15", key: "k"}
	m.pagedScans["s2"] = &pagedScan{owner: "conn2#0", key: "k"}
	m.keyScans[1] = &keyScan{owner: "conn1#0", pattern: "*"}
	m.keyScans[2] = &keyScan{owner: "conn2#0", pattern: "*"}

	m.snaps.lru.Add(snapshotKey("conn1#15", "hash", "omni:test:hash"), &snapshot{cost: 10})
	m.snaps.lru.Add(snapshotKey("conn1#0", "set", "omni:test:set"), &snapshot{cost: 10})
	m.snaps.lru.Add(snapshotKey("conn2#0", "hash", "a|b"), &snapshot{cost: 10})
	m.snaps.tooBig[snapshotKey("conn1#15", "set", "big")] = time.Now()

	m.ClearCache(&conn.ConnConfig{ID: "conn1"})

	if len(m.pagedScans) != 1 {
		t.Fatalf("分页会话应只剩 1 个，实得 %d", len(m.pagedScans))
	}
	if len(m.keyScans) != 1 {
		t.Fatalf("键分页会话应只剩 1 个，实得 %d", len(m.keyScans))
	}
	if p := m.snaps.lru.Len(); p != 1 {
		t.Fatalf("快照应只剩 1 份（conn2 的），实得 %d", p)
	}
	if _, ok := m.snaps.tooBig[snapshotKey("conn1#15", "set", "big")]; ok {
		t.Fatalf("「太大」负缓存也应清掉，否则刷新后不会再尝试")
	}
}