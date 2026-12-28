package auth

import (
	"errors"
	"testing"
	"time"
)

// TestLoginLockout 连续失败达到阈值后必须拒绝（包括「这时的密码是对的」），
// 否则限速形同虚设：攻击者在锁定期间仍然可以通过响应差异继续试。
func TestLoginLockout(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Lock#Check2026")
	s := NewService(openTemp(t))

	for i := 0; i < loginMaxFails; i++ {
		if _, _, err := s.LoginWithClient("admin", "wrong-pass", "10.0.0.1"); err == nil {
			t.Fatalf("第 %d 次错误密码不应通过", i+1)
		} else {
			var limited *ErrTooManyAttempts
			if errors.As(err, &limited) {
				t.Fatalf("第 %d 次错误密码就被限速，阈值应为 %d", i+1, loginMaxFails)
			}
		}
	}

	_, _, err := s.LoginWithClient("admin", "Lock#Check2026", "10.0.0.1")
	var limited *ErrTooManyAttempts
	if !errors.As(err, &limited) {
		t.Fatalf("达到失败上限后即使密码正确也应返回限速错误，实际 %v", err)
	}
	if limited.RetryAfter <= 0 || limited.RetryAfter > loginLock {
		t.Fatalf("RetryAfter 应为 (0, %s]，实际 %s", loginLock, limited.RetryAfter)
	}

	// 换一个来源地址不受影响（限速键是 用户名+来源）
	if _, _, err := s.LoginWithClient("admin", "Lock#Check2026", "10.0.0.2"); err != nil {
		t.Fatalf("其它来源不应被同一账号的锁定影响: %v", err)
	}
}

// TestLoginSuccessResetsCounter 成功登录清零计数，避免「错几次、对一次、再错几次」被误锁。
func TestLoginSuccessResetsCounter(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Reset#Check2026")
	s := NewService(openTemp(t))

	for round := 0; round < 3; round++ {
		for i := 0; i < loginMaxFails-1; i++ {
			_, _, _ = s.LoginWithClient("admin", "nope", "10.0.0.3")
		}
		if _, _, err := s.LoginWithClient("admin", "Reset#Check2026", "10.0.0.3"); err != nil {
			t.Fatalf("第 %d 轮正确密码应成功: %v", round+1, err)
		}
	}
}

// TestLoginUnknownUserSameError 不存在的账号与密码错误的返回必须完全一致，
// 且同样消耗一次计数（否则可用「是否被限速」反推账号是否存在）。
func TestLoginUnknownUserSameError(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Same#Check2026")
	s := NewService(openTemp(t))

	_, _, e1 := s.Login("admin", "bad")
	_, _, e2 := s.Login("no-such-user", "bad")
	if e1 == nil || e2 == nil {
		t.Fatal("两种情况都应失败")
	}
	if e1.Error() != e2.Error() {
		t.Fatalf("错误信息不应区分账号是否存在: %q vs %q", e1, e2)
	}

	// 不存在的账号同样会被限速
	for i := 0; i < loginMaxFails; i++ {
		_, _, _ = s.LoginWithClient("ghost", "bad", "10.0.0.4")
	}
	_, _, err := s.LoginWithClient("ghost", "bad", "10.0.0.4")
	var limited *ErrTooManyAttempts
	if !errors.As(err, &limited) {
		t.Fatalf("不存在的账号也应被限速，实际 %v", err)
	}
}

// TestLoginTimingNoUserEnumeration 账号不存在时也要走一次 bcrypt 比较，
// 响应时间不能明显快于「账号存在但密码错」。
func TestLoginTimingNoUserEnumeration(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Timing#Check2026")
	s := NewService(openTemp(t))

	measure := func(user string) time.Duration {
		start := time.Now()
		_, _, _ = s.Login(user, "definitely-wrong")
		return time.Since(start)
	}
	// 预热一次，避开首次 bcrypt 的初始化开销
	measure("warmup")

	var exists, missing time.Duration
	for i := 0; i < 5; i++ {
		exists += measure("admin")
		missing += measure("no-such-user")
	}
	// bcrypt cost 10 单次约几十毫秒，抖动很小；阈值放宽到 3 倍以免偶发抖动误报
	if exists > missing*3 || missing > exists*3 {
		t.Fatalf("账号是否存在出现明显时间差异：存在 %s / 不存在 %s", exists, missing)
	}
}

// TestPasswordPolicy 口令强度：长度、常见弱口令、纯数字、全同字符、与用户名相同。
func TestPasswordPolicy(t *testing.T) {
	bad := map[string]string{
		"Ab1!x":          "admin",      // 太短
		"admin123":       "admin",      // 常见弱口令
		"12345678":       "admin",      // 纯数字
		"aaaaaaaa":       "admin",      // 单字符重复
		"Admin":          "admin",      // 与用户名相同（大小写不敏感）
		"password":       "someone",    // 常见弱口令
		"omniconsole":    "someone",    // 内置词
		"11111111":       "someone",    // 纯数字
		"00000000":       "someone",    // 纯数字
	}
	for pass, user := range bad {
		if err := validatePassword(user, pass); err == nil {
			t.Fatalf("弱口令 %q 应被拒绝", pass)
		}
	}
	good := []string{"Omni#2026ok", "Zx7-Passw0rd", "运维口令2026a", "aB3$xyz9"}
	for _, pass := range good {
		if err := validatePassword("admin", pass); err != nil {
			t.Fatalf("合法口令 %q 被拒绝: %v", pass, err)
		}
	}
}

// TestCreateUserRejectsWeakPassword 通过服务入口验证：创建用户时弱口令被拒。
func TestCreateUserRejectsWeakPassword(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Create#Check2026")
	s := NewService(openTemp(t))
	if err := s.CreateUser("ops", "123456", "user"); err == nil {
		t.Fatal("6 位纯数字口令应被拒绝")
	}
	if err := s.CreateUser("ops", "Ops#2026pass", "user"); err != nil {
		t.Fatalf("合法口令应创建成功: %v", err)
	}
}
