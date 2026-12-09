package ssh

import (
	"testing"
	"time"

	"omni-console/engine/internal/conn"
)

func TestDialTimeoutOf(t *testing.T) {
	cases := []struct {
		extra map[string]string
		want  time.Duration
	}{
		{nil, 5 * time.Second},
		{map[string]string{"dialTimeoutSeconds": "20"}, 20 * time.Second},
		{map[string]string{"dialTimeoutSeconds": "0"}, 5 * time.Second},   // 非正数忽略
		{map[string]string{"dialTimeoutSeconds": "300"}, 5 * time.Second}, // 超过 120 秒忽略
		{map[string]string{"dialTimeoutSeconds": "x"}, 5 * time.Second},
	}
	for _, c := range cases {
		cfg := &conn.ConnConfig{Extra: c.extra}
		if got := dialTimeoutOf(cfg); got != c.want {
			t.Fatalf("extra=%v: got %v, want %v", c.extra, got, c.want)
		}
	}
}