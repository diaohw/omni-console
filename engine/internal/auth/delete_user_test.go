package auth

import (
	"testing"
)

// TestDeleteUserClearsPrefs 删账号时它的界面偏好必须一起清掉：
// user_pref 按用户名做主键，账号删了之后这些行永远读不到，只会越攒越多。
func TestDeleteUserClearsPrefs(t *testing.T) {
	t.Setenv("OMNI_ADMIN_PASSWORD", "Admin#Check2026")
	st := openTemp(t)
	s := NewService(st)

	if err := s.CreateUser("qa_pref_user", "Pref#Check2026", "user"); err != nil {
		t.Fatalf("创建测试账号失败: %v", err)
	}
	if err := st.SavePrefs("qa_pref_user", map[string]string{"theme.mode": "dark", "grid.pageSize": "100"}); err != nil {
		t.Fatalf("写入偏好失败: %v", err)
	}
	if prefs, err := st.ListPrefs("qa_pref_user"); err != nil || len(prefs) == 0 {
		t.Fatalf("偏好应已写入，实际 %v / %v", prefs, err)
	}

	if err := s.DeleteUser("qa_pref_user", "admin"); err != nil {
		t.Fatalf("删除账号失败: %v", err)
	}

	prefs, err := st.ListPrefs("qa_pref_user")
	if err != nil {
		t.Fatalf("读取偏好失败: %v", err)
	}
	if len(prefs) != 0 {
		t.Fatalf("账号删除后不应残留偏好，实际 %v", prefs)
	}
}
