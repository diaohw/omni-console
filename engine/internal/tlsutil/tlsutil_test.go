package tlsutil

import (
	"testing"

	"omni-console/engine/internal/conn"
)

// 未启用 TLS 时必须返回 nil，调用方据此保持明文连接。
func TestConfigDisabled(t *testing.T) {
	cfg := &conn.ConnConfig{Host: "db.local"}
	got, enabled, err := Config(cfg, cfg.Host)
	if err != nil || enabled || got != nil {
		t.Fatalf("禁用 TLS 时应当返回 nil,false,nil，实际 %v,%v,%v", got, enabled, err)
	}
}

// required / preferred 只加密不校验证书；verify* 才校验。
func TestVerifyMode(t *testing.T) {
	cases := map[string]bool{
		"":            false,
		"preferred":   false,
		"required":    false,
		"verify-ca":   true,
		"verify-full": true,
		"VERIFY-FULL": true,
	}
	for mode, want := range cases {
		cfg := &conn.ConnConfig{SSL: &conn.SSLConfig{Enabled: true, Mode: mode}}
		if got := VerifyMode(cfg); got != want {
			t.Fatalf("mode %q: got %v, want %v", mode, got, want)
		}
	}
}

func TestConfigInsecureAndCA(t *testing.T) {
	cfg := &conn.ConnConfig{Host: "db.local", SSL: &conn.SSLConfig{Enabled: true, Mode: "required"}}
	tlsCfg, enabled, err := Config(cfg, cfg.Host)
	if err != nil || !enabled {
		t.Fatalf("启用 TLS 失败: %v", err)
	}
	if !tlsCfg.InsecureSkipVerify {
		t.Fatal("required 模式应当跳过证书校验")
	}
	if tlsCfg.ServerName != "db.local" {
		t.Fatalf("ServerName 应为真实主机名，实际 %q", tlsCfg.ServerName)
	}

	// 非法 CA 必须报错，而不是静默忽略（否则用户以为校验证书生效了）
	bad := &conn.ConnConfig{Host: "db.local", SSL: &conn.SSLConfig{Enabled: true, Mode: "verify-full", CA: "not-a-pem"}}
	if _, _, err := Config(bad, bad.Host); err == nil {
		t.Fatal("非法 CA 应当返回错误")
	}
}

// 证书变化必须改变指纹，否则缓存客户端不会重建。
func TestFingerprintChanges(t *testing.T) {
	base := &conn.ConnConfig{SSL: &conn.SSLConfig{Enabled: true, Mode: "required"}}
	other := &conn.ConnConfig{SSL: &conn.SSLConfig{Enabled: true, Mode: "required", CA: "ca-pem"}}
	if Fingerprint(base) == Fingerprint(other) {
		t.Fatal("CA 变化时指纹应当不同")
	}
	if Fingerprint(base) == Fingerprint(&conn.ConnConfig{}) {
		t.Fatal("开关 TLS 时指纹应当不同")
	}
}