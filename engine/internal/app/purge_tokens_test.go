package app

import (
	"path/filepath"
	"testing"
	"time"

	"omni-console/engine/internal/policy"
	"omni-console/engine/internal/store"
)

// TestPurgeSafetyTokensEvery 定时清扫必须真的把过期令牌删掉：
// 签发路径上的顺带清理只在有人操作时触发，空闲控制台全靠这个 ticker。
func TestPurgeSafetyTokensEvery(t *testing.T) {
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "purge.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sw := store.NewSwappable(st)

	now := time.Now().Unix()
	expired := policy.SharedToken{
		Kind:      "confirm",
		Token:     "expired-token",
		ConnID:    "conn-1",
		Action:    "DROP TABLE t",
		Risk:      "high",
		ExpiresAt: now - 60,
	}
	alive := policy.SharedToken{
		Kind:      "confirm",
		Token:     "alive-token",
		ConnID:    "conn-1",
		Action:    "DROP TABLE t",
		Risk:      "high",
		ExpiresAt: now + 3600,
	}
	for _, tok := range []policy.SharedToken{expired, alive} {
		if err := sw.SaveSafetyToken(tok); err != nil {
			t.Fatalf("写入令牌失败: %v", err)
		}
	}

	go purgeSafetyTokensEvery(sw, 20*time.Millisecond)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, err := sw.GetSafetyToken("confirm", "expired-token")
		if err != nil {
			t.Fatalf("读取令牌失败: %v", err)
		}
		if got == nil {
			// 过期令牌已清掉，未过期的必须还在
			if keep, err := sw.GetSafetyToken("confirm", "alive-token"); err != nil || keep == nil {
				t.Fatalf("未过期令牌不应被清掉: %v / %v", keep, err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("3 秒内过期令牌没有被定时任务清理")
}
