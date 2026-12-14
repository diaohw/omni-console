package capability

import (
	"context"
	"os"
	"strconv"
	"testing"

	"omni-console/engine/internal/conn"
)

// TestPingDameng 是达梦「测试连接」能力的联调用例。
//
// 默认跳过；指到真实实例时执行：
//
//	OMNI_TEST_DM_HOST=127.0.0.1 go test ./internal/capability -run TestPingDameng -v
//
// 端口/账号可用 OMNI_TEST_DM_PORT / OMNI_TEST_DM_USER / OMNI_TEST_DM_PASS 覆盖。
func TestPingDameng(t *testing.T) {
	host := os.Getenv("OMNI_TEST_DM_HOST")
	if host == "" {
		t.Skip("未设置 OMNI_TEST_DM_HOST，跳过达梦联调用例")
	}
	port := 5236
	if v := os.Getenv("OMNI_TEST_DM_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("OMNI_TEST_DM_PORT 不是合法端口: %v", err)
		}
		port = p
	}
	user := envOr("OMNI_TEST_DM_USER", "SYSDBA")
	pass := envOr("OMNI_TEST_DM_PASS", "SYSDBA001")

	cfg := &conn.ConnConfig{
		Type: conn.TypeDM, Host: host, Port: port,
		User: user, Password: pass, Schema: "SYSDBA",
	}
	r := NewRegistry()
	RegisterDatabase(r)
	cap, ok := r.Get(conn.TypeDM)
	if !ok {
		t.Fatal("达梦连接测试能力未注册")
	}
	if err := cap.Test(context.Background(), cfg); err != nil {
		t.Fatalf("达梦连接测试失败: %v", err)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
