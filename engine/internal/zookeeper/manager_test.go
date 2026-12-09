package zookeeper

import (
	"testing"
	"time"

	"omni-console/engine/internal/conn"
)

func TestSessionTimeoutOf(t *testing.T) {
	cases := []struct {
		extra map[string]string
		want  time.Duration
	}{
		{nil, 10 * time.Second},
		{map[string]string{"sessionTimeoutSeconds": "30"}, 30 * time.Second},
		{map[string]string{"sessionTimeoutSeconds": "1"}, 10 * time.Second},   // 低于下限忽略
		{map[string]string{"sessionTimeoutSeconds": "999"}, 10 * time.Second}, // 高于上限忽略
		{map[string]string{"sessionTimeoutSeconds": "abc"}, 10 * time.Second},
	}
	for _, c := range cases {
		cfg := &conn.ConnConfig{Extra: c.extra}
		if got := sessionTimeoutOf(cfg); got != c.want {
			t.Fatalf("extra=%v: got %v, want %v", c.extra, got, c.want)
		}
	}
}

func TestAuthPayloadOf(t *testing.T) {
	if got := authPayloadOf(&conn.ConnConfig{}); got != nil {
		t.Fatalf("无用户名应返回 nil，实际 %q", got)
	}
	got := authPayloadOf(&conn.ConnConfig{User: "omni", Password: "pwd"})
	if string(got) != "omni:pwd" {
		t.Fatalf("digest 凭据应为 user:password，实际 %q", got)
	}
}

func TestAuthSchemeOf(t *testing.T) {
	if got := authSchemeOf(&conn.ConnConfig{}); got != "digest" {
		t.Fatalf("默认 scheme 应为 digest，实际 %s", got)
	}
	if got := authSchemeOf(&conn.ConnConfig{Extra: map[string]string{"zkAuthScheme": "SASL"}}); got != "sasl" {
		t.Fatalf("scheme 应转小写，实际 %s", got)
	}
}