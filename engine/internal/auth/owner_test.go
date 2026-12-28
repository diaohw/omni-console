package auth

import (
	"strings"
	"testing"

	"omni-console/engine/internal/store"
)

// owner 保护：初始账户是集群模式的最后一道保险，不能被删除或降级；
// 其他账号允许被提升为管理员（多人运维时分散职责）。
func TestOwnerCannotBeDeletedOrDemoted(t *testing.T) {
	st := openTemp(t)
	t.Setenv("OMNI_ADMIN_USER", "admin")
	t.Setenv("OMNI_ADMIN_PASSWORD", "Owner#Pass2026")
	svc := NewService(st)

	owner, err := st.GetUser("admin")
	if err != nil || owner == nil {
		t.Fatalf("读取初始账户失败: %v", err)
	}
	if !owner.IsOwner {
		t.Fatal("首次初始化的管理员应标记为初始账户")
	}

	if err := svc.DeleteUser("admin", "someone"); err == nil || !strings.Contains(err.Error(), "初始账户") {
		t.Fatalf("初始账户应不可删除，实际 err=%v", err)
	}
	if err := svc.SetRole("admin", "user", "someone"); err == nil || !strings.Contains(err.Error(), "初始账户") {
		t.Fatalf("初始账户应不可降级，实际 err=%v", err)
	}

	// 提升其他账号为管理员：允许
	if err := svc.CreateUser("ops", "Ops#Pass2026!", "user"); err != nil {
		t.Fatalf("创建普通用户失败: %v", err)
	}
	if err := svc.SetRole("ops", "admin", "admin"); err != nil {
		t.Fatalf("应允许把普通用户提升为管理员: %v", err)
	}
	rec, err := st.GetUser("ops")
	if err != nil || rec.Role != "admin" || rec.IsOwner {
		t.Fatalf("提升后的账号状态不对: %+v err=%v", rec, err)
	}
	// 被提升的管理员也不能反过来降级初始账户
	if err := svc.SetRole("admin", "user", "ops"); err == nil {
		t.Fatal("初始账户不应被其他管理员降级")
	}
	// 也不能降级自己（避免把自己锁在门外）
	if err := svc.SetRole("ops", "user", "ops"); err == nil || !strings.Contains(err.Error(), "当前登录账号") {
		t.Fatalf("不应允许降级当前登录账号，实际 err=%v", err)
	}
	// 更不能重置初始账户的密码（否则等于接管 owner）
	if err := svc.SetPassword("admin", "Taken#Pass2026", "ops"); err == nil || !strings.Contains(err.Error(), "初始账户") {
		t.Fatalf("其他管理员不应能重置初始账户密码，实际 err=%v", err)
	}
	// 初始账户自己改密可以
	if err := svc.SetPassword("admin", "Owner#Pass2027", "admin"); err != nil {
		t.Fatalf("初始账户应能修改自己的密码: %v", err)
	}
	// 但可以删除其他管理员以外的普通账号
	if err := svc.DeleteUser("ops", "admin"); err != nil {
		t.Fatalf("非初始账户且非最后一个管理员应可删除: %v", err)
	}
}

// 集群入口（NewClusterService）首次初始化的管理员必须是初始账户：
// 它和单机入口走的是不同的 Bootstrap 分支，漏设标记会让 owner 保护静默失效。
func TestClusterBootstrapMarksOwner(t *testing.T) {
	st := openTemp(t)
	t.Setenv("OMNI_ADMIN_USER", "cluster")
	t.Setenv("OMNI_ADMIN_PASSWORD", "Cluster#Pass2026")
	_, boot, err := NewClusterService(st)
	if err != nil {
		t.Fatalf("集群初始化失败: %v", err)
	}
	if !boot.Created {
		t.Fatal("空库应创建初始管理员")
	}
	rec, err := st.GetUser("cluster")
	if err != nil || rec == nil {
		t.Fatalf("读取集群初始管理员失败: %v", err)
	}
	if rec.Role != "admin" || !rec.IsOwner {
		t.Fatalf("集群初始管理员应同时是初始账户: %+v", rec)
	}
}

// 老库升级：没有 owner 标记时，启动服务应把最早创建的管理员补标记，
// 否则切换存储后 owner 保护会静默失效。
func TestEnsureOwnerBackfillsLegacyUser(t *testing.T) {
	st := openTemp(t)
	t.Setenv("OMNI_ADMIN_USER", "legacy")
	t.Setenv("OMNI_ADMIN_PASSWORD", "Legacy#Pass2026")
	// 直接写一条没有 owner 标记的管理员，模拟迁移脚本未回填的极端情况
	if err := st.SaveUser(&store.UserRecord{
		ID:           "u_legacy",
		Username:     "legacy",
		PasswordHash: "x",
		Role:         "admin",
		CreatedAt:    100,
	}); err != nil {
		t.Fatalf("准备历史用户失败: %v", err)
	}
	_ = NewService(st)
	rec, err := st.GetUser("legacy")
	if err != nil || rec == nil {
		t.Fatalf("读取历史用户失败: %v", err)
	}
	if !rec.IsOwner {
		t.Fatal("历史管理员应被补标记为初始账户")
	}
}

// 集群入口对老库同样要补标记（升级路径，不走 ensureAdmin）。
func TestClusterServiceBackfillsLegacyOwner(t *testing.T) {
	st := openTemp(t)
	if err := st.SaveUser(&store.UserRecord{
		ID:           "u_old",
		Username:     "oldadmin",
		PasswordHash: "x",
		Role:         "admin",
		CreatedAt:    100,
	}); err != nil {
		t.Fatalf("准备历史用户失败: %v", err)
	}
	t.Setenv("OMNI_MASTER_KEY", "Omni-Test-Master-Key-0123456789abcdef")
	if _, _, err := NewClusterService(st); err != nil {
		t.Fatalf("集群服务启动失败: %v", err)
	}
	rec, err := st.GetUser("oldadmin")
	if err != nil || rec == nil {
		t.Fatalf("读取历史管理员失败: %v", err)
	}
	if !rec.IsOwner {
		t.Fatal("集群入口应把历史管理员补标记为初始账户")
	}
}