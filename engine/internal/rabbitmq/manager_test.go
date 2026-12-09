package rabbitmq

import (
	"testing"

	"omni-console/engine/internal/conn"
)

func TestMgmtBase(t *testing.T) {
	cases := []struct {
		port int
		want string
	}{
		{5672, "http://127.0.0.1:15672/api"}, // AMQP 端口自动换算到管理端口
		{5671, "http://127.0.0.1:15671/api"}, // TLS AMQP 对应 TLS 管理端口
		{15672, "http://127.0.0.1:15672/api"},
		{8080, "http://127.0.0.1:8080/api"},
	}
	for _, c := range cases {
		cfg := &conn.ConnConfig{Host: "127.0.0.1", Port: c.port}
		if got := mgmtBase(cfg); got != c.want {
			t.Fatalf("port %d: got %s, want %s", c.port, got, c.want)
		}
	}
}