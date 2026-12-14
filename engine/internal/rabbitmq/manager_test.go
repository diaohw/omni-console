package rabbitmq

import (
	"testing"

	"omni-console/engine/internal/conn"
)

func TestMgmtBase(t *testing.T) {
	m := NewManager(nil)
	cases := []struct {
		port int
		tls  bool
		want string
	}{
		{5672, false, "http://127.0.0.1:15672/api"},  // AMQP 端口自动换算到管理端口
		{5671, true, "https://127.0.0.1:15671/api"},  // TLS AMQP 对应 TLS 管理端口，走 https
		{15672, false, "http://127.0.0.1:15672/api"},
		{8080, false, "http://127.0.0.1:8080/api"},
	}
	for _, c := range cases {
		cfg := &conn.ConnConfig{Host: "127.0.0.1", Port: c.port}
		if c.tls {
			cfg.SSL = &conn.SSLConfig{Enabled: true, Mode: "required"}
		}
		got, err := m.mgmtBase(cfg)
		if err != nil {
			t.Fatalf("port %d: unexpected error %v", c.port, err)
		}
		if got != c.want {
			t.Fatalf("port %d: got %s, want %s", c.port, got, c.want)
		}
	}
}

// 默认 vhost 必须在路径里写成 %2F，否则拼出 queues///get 这种非法地址。
func TestVhostPath(t *testing.T) {
	cases := map[string]string{
		"":      "%2F",
		"/":     "%2F",
		"prod":  "prod",
		"/prod": "%2Fprod",
		"a b":   "a%20b",
	}
	for in, want := range cases {
		if got := vhostPath(in); got != want {
			t.Fatalf("vhost %q: got %s, want %s", in, got, want)
		}
	}
}