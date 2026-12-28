package auth

import (
	"path/filepath"
	"testing"

	"omni-console/engine/internal/store"
)

// openTemp 打开一个临时 SQLite 元数据库（每个调用都跑一遍 migrate，顺带验证 session 建表 DDL）。
func openTemp(t *testing.T) *store.SQLStore {
	t.Helper()
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "omni-test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// TestSessionSurvivesRestart 模拟进程重启：用同一个库重新构造 Service，旧 token 仍有效。
func TestSessionSurvivesRestart(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Sess#Check2026")
	dbPath := filepath.Join(t.TempDir(), "omni.db")

	st1, err := store.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	s1 := NewService(st1)
	token, user, err := s1.Login("admin", "Sess#Check2026")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if user.Role != "admin" {
		t.Fatalf("role = %s", user.Role)
	}
	_ = st1.Close()

	// 重新打开同一个库 = 引擎/容器重启
	st2, err := store.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	s2 := NewService(st2)

	name, ok := s2.Validate(token)
	if !ok || name != "admin" {
		t.Fatalf("重启后旧 token 应仍有效，got name=%q ok=%v", name, ok)
	}
	if _, ok := s2.CurrentUser(token); !ok {
		t.Fatal("重启后 CurrentUser 应能取到账号")
	}
}

// TestLogoutRevokesPersistedSession 退出登录后，重启也不能再用这个 token。
func TestLogoutRevokesPersistedSession(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Sess#Check2026")
	dbPath := filepath.Join(t.TempDir(), "omni.db")

	st1, err := store.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	s1 := NewService(st1)
	token, _, err := s1.Login("admin", "Sess#Check2026")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	s1.Logout(token)
	_ = st1.Close()

	st2, err := store.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	if _, ok := NewService(st2).Validate(token); ok {
		t.Fatal("退出登录后 token 不应再有效")
	}
}

// TestPasswordChangeDropsSessions 改密码会让该账号所有会话立即失效。
func TestPasswordChangeDropsSessions(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Sess#Check2026")
	st := openTemp(t)
	s := NewService(st)

	token, _, err := s.Login("admin", "Sess#Check2026")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := s.SetPassword("admin", "NewPass#2026", "admin"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if _, ok := s.Validate(token); ok {
		t.Fatal("改密码后旧 token 应失效")
	}
	if _, err := st.GetSession(token); err == nil {
		t.Fatal("改密码后库里不应留下该会话")
	}
	if _, _, err := s.Login("admin", "NewPass#2026"); err != nil {
		t.Fatalf("新密码应能登录: %v", err)
	}
}

// TestDeleteUserDropsSessions 删账号会顺手清掉它的会话（否则 token 能用到过期）。
func TestDeleteUserDropsSessions(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Sess#Check2026")
	st := openTemp(t)
	s := NewService(st)

	if err := s.CreateUser("bob", "BobPass#2026", "user"); err != nil {
		t.Fatalf("create: %v", err)
	}
	bobToken, _, err := s.Login("bob", "BobPass#2026")
	if err != nil {
		t.Fatalf("login bob: %v", err)
	}
	if err := s.DeleteUser("bob", "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := s.Validate(bobToken); ok {
		t.Fatal("账号已删除，它的 token 不应再有效")
	}
	if users, _ := st.ListUsers(); len(users) != 1 {
		t.Fatalf("用户数 = %d", len(users))
	}
}

// TestExpiredSessionRejected 过期会话即使还在库里也不能通过校验。
func TestExpiredSessionRejected(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Sess#Check2026")
	st := openTemp(t)
	s := NewService(st)

	token, _, err := s.Login("admin", "Sess#Check2026")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	// 手动把过期时间改到过去
	if err := st.SaveSession(&store.SessionRecord{
		Token: token, Username: "admin", CreatedAt: 1, ExpiresAt: 1, LastSeen: 1,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	// 先让内存缓存失效（模拟重启后从库读）
	s.forget(token)
	if _, ok := s.Validate(token); ok {
		t.Fatal("过期会话不应通过")
	}
}

// TestTTLFromEnv 会话有效期可由环境变量配置。
func TestTTLFromEnv(t *testing.T) {
	t.Setenv("OMNI_SESSION_TTL_HOURS", "48")
	if got := sessionTTL().Hours(); got != 48 {
		t.Fatalf("ttl = %v h", got)
	}
	t.Setenv("OMNI_SESSION_TTL_HOURS", "bogus")
	if got := sessionTTL(); got != DefaultSessionTTL {
		t.Fatalf("非法值应回退默认，got %v", got)
	}
}
