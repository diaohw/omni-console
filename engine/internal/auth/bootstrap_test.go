package auth

import (
	"strings"
	"testing"
)

func TestValidateBootstrapPassword(t *testing.T) {
	cases := []struct {
		name string
		pass string
		ok   bool
	}{
		{"strong", "Kp7#vQ2mZ9xLr4Tb", true},
		{"strong with symbols and unicode", "Strong-Pass-九二零二六", true},
		{"legacy default", "admin123", false},
		{"default admin prefix", "Admin123", false},
		{"too short", "Ab3#short", false},
		{"too few classes", "abcdefghijklmnop", false},
		{"three classes no symbol", "Abcdefgh1234", true},
		{"whitespace", "Kp7#vQ2m Z9xLr4Tb", false},
		{"too long for bcrypt", "Aa1#" + strings.Repeat("x", 70), false},
	}
	for _, tc := range cases {
		err := ValidateBootstrapPassword(tc.pass)
		if tc.ok && err != nil {
			t.Errorf("%s: expected valid, got %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: expected rejection for %q", tc.name, tc.pass)
		}
	}
}

func TestClusterServiceRejectsWeakConfiguredPassword(t *testing.T) {
	for _, pass := range []string{"admin123", "short", "alllowercaseletters"} {
		st := openTemp(t)
		t.Setenv("OMNI_ADMIN_PASSWORD", pass)
		t.Setenv("OMNI_ADMIN_USER", "")
		_, _, err := NewClusterService(st)
		if err == nil {
			t.Fatalf("password %q: expected cluster bootstrap to fail", pass)
		}
		if !strings.Contains(err.Error(), "OMNI_ADMIN_PASSWORD") {
			t.Fatalf("password %q: error should be actionable, got %v", pass, err)
		}
		users, lerr := st.ListUsers()
		if lerr != nil {
			t.Fatalf("list users: %v", lerr)
		}
		if len(users) != 0 {
			t.Fatalf("password %q: weak bootstrap must not create a user", pass)
		}
	}
}

func TestClusterServiceGeneratesRandomPasswordOnce(t *testing.T) {
	st := openTemp(t)
	t.Setenv("OMNI_ADMIN_USER", "")
	t.Setenv("OMNI_ADMIN_PASSWORD", "")

	svc, boot, err := NewClusterService(st)
	if err != nil {
		t.Fatalf("first bootstrap: %v", err)
	}
	if !boot.Created || boot.Username != "admin" {
		t.Fatalf("unexpected bootstrap: %+v", boot)
	}
	if boot.GeneratedPassword == "" {
		t.Fatal("expected a generated password when OMNI_ADMIN_PASSWORD is unset")
	}
	if err := ValidateBootstrapPassword(boot.GeneratedPassword); err != nil {
		t.Fatalf("generated password is weak: %v", err)
	}
	if _, _, err := svc.Login("admin", boot.GeneratedPassword); err != nil {
		t.Fatalf("login with generated password: %v", err)
	}

	// 再次启动（已存在用户）：不再创建、不再输出口令，也不受环境变量影响。
	t.Setenv("OMNI_ADMIN_PASSWORD", "Another#StrongPass2026")
	svc2, boot2, err := NewClusterService(st)
	if err != nil {
		t.Fatalf("second bootstrap: %v", err)
	}
	if boot2.Created || boot2.GeneratedPassword != "" {
		t.Fatalf("existing users must not be re-bootstrapped: %+v", boot2)
	}
	if _, _, err := svc2.Login("admin", boot.GeneratedPassword); err != nil {
		t.Fatalf("existing generated password must keep working: %v", err)
	}
	if _, _, err := svc2.Login("admin", "Another#StrongPass2026"); err == nil {
		t.Fatal("existing user must not be overwritten by OMNI_ADMIN_PASSWORD")
	}
}

func TestClusterServiceConfiguredStrongPassword(t *testing.T) {
	st := openTemp(t)
	t.Setenv("OMNI_ADMIN_USER", "ops-admin")
	t.Setenv("OMNI_ADMIN_PASSWORD", "Cluster#Init2026!")

	svc, boot, err := NewClusterService(st)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if !boot.Created || boot.Username != "ops-admin" || boot.GeneratedPassword != "" {
		t.Fatalf("unexpected bootstrap: %+v", boot)
	}
	_, user, err := svc.Login("ops-admin", "Cluster#Init2026!")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if user.Role != "admin" {
		t.Fatalf("bootstrap user role = %q, want admin", user.Role)
	}
}

func TestClusterServiceKeepsExistingUsers(t *testing.T) {
	st := openTemp(t)
	// 模拟旧版本已初始化过的库：通过兼容构造器写入用户（或已有普通用户）。
	t.Setenv("OMNI_ADMIN_USER", "legacy-admin")
	t.Setenv("OMNI_ADMIN_PASSWORD", "Legacy#Pass2025")
	legacy := NewService(st)
	if _, _, err := legacy.Login("legacy-admin", "Legacy#Pass2025"); err != nil {
		t.Fatalf("prepare legacy user: %v", err)
	}

	// 集群升级后：即使没有环境变量，也不能重置/重建已有用户。
	t.Setenv("OMNI_ADMIN_PASSWORD", "")
	t.Setenv("OMNI_ADMIN_USER", "")
	svc, boot, err := NewClusterService(st)
	if err != nil {
		t.Fatalf("cluster service with existing users: %v", err)
	}
	if boot.Created || boot.GeneratedPassword != "" {
		t.Fatalf("existing users must be preserved: %+v", boot)
	}
	if _, _, err := svc.Login("legacy-admin", "Legacy#Pass2025"); err != nil {
		t.Fatalf("existing user login after upgrade: %v", err)
	}
}
