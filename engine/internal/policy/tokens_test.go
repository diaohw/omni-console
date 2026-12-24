package policy

import (
	"testing"
	"time"
)

func TestUnlockLifecycle(t *testing.T) {
	ResetTokensForTest()
	tok, exp := IssueUnlock("c1", 60*time.Second)
	if tok == "" || !exp.After(time.Now()) {
		t.Fatalf("issue unlock failed: %q %v", tok, exp)
	}
	if !ValidateUnlock("c1", tok) {
		t.Fatal("fresh unlock token should validate")
	}
	if ValidateUnlock("c2", tok) {
		t.Fatal("unlock token must be bound to its connection")
	}
	// 过期后失效
	tokens.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if ValidateUnlock("c1", tok) {
		t.Fatal("expired unlock token must fail")
	}
	tokens.now = time.Now
	// 提前锁定
	tok2, _ := IssueUnlock("c1", 300*time.Second)
	LockConnection("c1", "")
	if ValidateUnlock("c1", tok2) {
		t.Fatal("locked token must fail")
	}
	// TTL 白名单：非法值回退 60s
	_, exp3 := IssueUnlock("c1", 999*time.Second)
	if d := time.Until(exp3); d > 61*time.Second || d < 55*time.Second {
		t.Fatalf("invalid ttl should fall back to 60s, got %v", d)
	}
}

func TestChallengeConfirmOneTime(t *testing.T) {
	ResetTokensForTest()
	fp := Fingerprint("exec", "DELETE FROM t WHERE id = 1")
	cid, _ := IssueChallenge("c1", "exec", fp, "high", "DDL/高危语句")
	if _, ok := ApproveChallenge("c2", cid); ok {
		t.Fatal("challenge must be bound to connection")
	}
	tok, ok := ApproveChallenge("c1", cid)
	if !ok || tok == "" {
		t.Fatal("approve challenge failed")
	}
	// 挑战已消费，不能重复兑换
	if _, ok := ApproveChallenge("c1", cid); ok {
		t.Fatal("challenge must be single-use")
	}
	if ConsumeConfirm("c1", Fingerprint("exec", "DROP TABLE t"), tok) {
		t.Fatal("confirm token must bind to sql fingerprint")
	}
	if !ConsumeConfirm("c1", fp, tok) {
		t.Fatal("confirm token should be accepted for matching fingerprint")
	}
	if ConsumeConfirm("c1", fp, tok) {
		t.Fatal("confirm token must be single-use")
	}
}