package kafka

import (
	"testing"

	"omni-console/engine/internal/conn"
)

// port=0 时必须补默认 9092：否则拼出「host」这种无端口地址，
// franz-go 会一直重连，前端只能看到笼统的超时。
func TestBrokersOf(t *testing.T) {
	cases := []struct {
		name string
		cfg  *conn.ConnConfig
		want []string
	}{
		{
			name: "单机默认端口",
			cfg:  &conn.ConnConfig{Host: "10.0.0.1"},
			want: []string{"10.0.0.1:9092"},
		},
		{
			name: "单机显式端口",
			cfg:  &conn.ConnConfig{Host: "10.0.0.1", Port: 9093},
			want: []string{"10.0.0.1:9093"},
		},
		{
			name: "多 broker 逗号分隔",
			cfg:  &conn.ConnConfig{Host: "a:9092, b:9093", Port: 9092},
			want: []string{"a:9092", "b:9093"},
		},
		{
			name: "bootstrapServers 覆盖",
			cfg: &conn.ConnConfig{Host: "127.0.0.1", Port: 9092, Extra: map[string]string{
				"bootstrapServers": "k1:9092,k2:9092",
			}},
			want: []string{"k1:9092", "k2:9092"},
		},
	}
	for _, c := range cases {
		got := brokersOf(c.cfg)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
}

func TestSaslMechanismOf(t *testing.T) {
	cases := map[string]string{
		"":             "plain",
		"plain":        "plain",
		"SCRAM-SHA-512": "scram-sha-512",
		"scram256":     "scram-sha-256",
		"none":         "none",
	}
	for in, want := range cases {
		cfg := &conn.ConnConfig{Extra: map[string]string{"saslMechanism": in}}
		if got := saslMechanismOf(cfg); got != want {
			t.Fatalf("mechanism %q: got %s, want %s", in, got, want)
		}
	}
}