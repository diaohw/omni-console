package capability

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"omni-console/engine/internal/conn"
)

// TestInfluxDBCapability 验证 InfluxDB 能力已注册，并会真实经由注册表走到
// /health、组织解析与 buckets 权限校验；org 缺失时返回明确错误。
func TestInfluxDBCapability(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_, _ = io.WriteString(w, `{"name":"influxdb","status":"pass","version":"2.7.11","commit":"abc"}`)
		case "/api/v2/orgs":
			_, _ = io.WriteString(w, `{"orgs":[{"id":"org-1","name":"team"}]}`)
		case "/api/v2/buckets":
			_, _ = io.WriteString(w, `{"buckets":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse httptest URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("split httptest host/port: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse httptest port: %v", err)
	}

	r := NewRegistry()
	RegisterInfluxDB(r)
	cap, ok := r.Get(conn.TypeInfluxDB)
	if !ok {
		t.Fatal("InfluxDB capability was not registered")
	}
	if got := cap.Type(); got != conn.TypeInfluxDB {
		t.Errorf("capability.Type() = %q, want %q", got, conn.TypeInfluxDB)
	}

	cfg := &conn.ConnConfig{
		Type:     conn.TypeInfluxDB,
		Host:     host,
		Port:     port,
		Password: "token",
		Extra:    map[string]string{"org": "team"},
	}
	if err := r.Test(context.Background(), cfg); err != nil {
		t.Fatalf("registry.Test(InfluxDB) error = %v", err)
	}
	if err := cap.Close(context.Background(), "session"); err != nil {
		t.Errorf("influxCapability.Close() error = %v", err)
	}

	missingOrg := *cfg
	missingOrg.Extra = nil
	if err := r.Test(context.Background(), &missingOrg); err == nil || !strings.Contains(err.Error(), "influxdb: organization is required") {
		t.Errorf("registry.Test without org error = %v, want organization is required", err)
	}
}
