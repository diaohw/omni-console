package store

import (
	"path/filepath"
	"testing"
	"time"

	"omni-console/engine/internal/policy"
)

func TestSharedSafetyTokenStore(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "safety-tokens.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()
	policy.ResetTokensForTest()
	policy.SetSharedTokenStore(st)
	defer func() {
		policy.SetSharedTokenStore(nil)
		policy.ResetTokensForTest()
	}()

	tok, exp := policy.IssueUnlock("c1", 60*time.Second)
	if tok == "" || !exp.After(time.Now()) {
		t.Fatalf("issue unlock failed: %q %v", tok, exp)
	}
	if !policy.ValidateUnlock("c1", tok) {
		t.Fatal("shared unlock token should validate")
	}
	if policy.ValidateUnlock("c2", tok) {
		t.Fatal("unlock token must bind to connection")
	}
	// 模拟另一个副本：直接通过 store 读取到令牌，说明不是进程内存独享
	rec, err := st.GetSafetyToken("unlock", tok)
	if err != nil || rec == nil || rec.ConnID != "c1" {
		t.Fatalf("token should be persisted in shared store, rec=%+v err=%v", rec, err)
	}
	policy.LockConnection("c1", "")
	if policy.ValidateUnlock("c1", tok) {
		t.Fatal("locked token must fail")
	}

	fp := policy.Fingerprint("redis_exec", `{"args":["FLUSHALL"]}`)
	cid, _ := policy.IssueChallenge("c1", "redis_exec", fp, policy.RiskHigh, "high-risk")
	if _, ok := policy.ApproveChallenge("c2", cid); ok {
		t.Fatal("challenge must bind to connection")
	}
	confirm, ok := policy.ApproveChallenge("c1", cid)
	if !ok || confirm == "" {
		t.Fatal("approve challenge failed")
	}
	if _, ok := policy.ApproveChallenge("c1", cid); ok {
		t.Fatal("challenge must be single-use")
	}
	if policy.ConsumeConfirm("c1", "other-fp", confirm) {
		t.Fatal("confirm token must bind to fingerprint")
	}
	if !policy.ConsumeConfirm("c1", fp, confirm) {
		t.Fatal("confirm token should be accepted")
	}
	if policy.ConsumeConfirm("c1", fp, confirm) {
		t.Fatal("confirm token must be single-use")
	}
	// 清理过期令牌
	if err := st.SaveSafetyToken(policy.SharedToken{Kind: "unlock", Token: "expired", ConnID: "c1", ExpiresAt: time.Now().Add(-time.Second).Unix()}); err != nil {
		t.Fatalf("save expired token: %v", err)
	}
	if err := st.PurgeSafetyTokens(time.Now().Unix()); err != nil {
		t.Fatalf("purge tokens: %v", err)
	}
	if rec, _ := st.GetSafetyToken("unlock", "expired"); rec != nil {
		t.Fatal("expired token should be purged")
	}
}