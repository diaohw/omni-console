package influxdb

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"omni-console/engine/internal/conn"
)

// capturedRequest 记录假 Influx 服务收到的请求，便于断言方法、路径、参数与请求体。
type capturedRequest struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
	Body   string
}

type requestLog struct {
	mu    sync.Mutex
	calls []capturedRequest
}

func (l *requestLog) add(r *http.Request, body []byte) {
	header := r.Header.Clone()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, capturedRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		Query:  r.URL.Query(),
		Header: header,
		Body:   string(body),
	})
}

func (l *requestLog) all() []capturedRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]capturedRequest, len(l.calls))
	copy(out, l.calls)
	return out
}

func (l *requestLog) forPath(path string) []capturedRequest {
	out := make([]capturedRequest, 0, 4)
	for _, c := range l.all() {
		if c.Path == path {
			out = append(out, c)
		}
	}
	return out
}

// startRecorder 启动假 Influx 服务；它先记录完整请求体，再把 body 还原交给 handler。
func startRecorder(t *testing.T, handle http.HandlerFunc) (*httptest.Server, *requestLog) {
	t.Helper()
	log := &requestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		log.add(r, body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

// mustConfig 构造指向 httptest 服务器的 InfluxDB 连接配置。
func mustConfig(t *testing.T, srv *httptest.Server, id, org string) *conn.ConnConfig {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server url: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse test server port: %v", err)
	}
	return &conn.ConnConfig{
		ID:       id,
		Name:     "test-influx",
		Type:     conn.TypeInfluxDB,
		Host:     u.Hostname(),
		Port:     port,
		Password: "test-token",
		Extra:    map[string]string{"org": org},
	}
}

// fakeJSON 写出假 Influx 的 JSON 响应。
func fakeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// annotatedValueCSV 生成 schema.* 函数常见的单列 annotated CSV（只有 _value）。
func annotatedValueCSV(values ...string) string {
	var b strings.Builder
	b.WriteString("#datatype,string,long,string\n#group,false,false,false\n#default,_result,,\n")
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"", "result", "table", "_value"})
	for _, v := range values {
		_ = w.Write([]string{"", "", "0", v})
	}
	w.Flush()
	return b.String()
}

// fluxRequest 是 POST /api/v2/query 的请求体。
type fluxRequest struct {
	Query   string `json:"query"`
	Dialect struct {
		Header      bool     `json:"header"`
		Delimiter   string   `json:"delimiter"`
		Annotations []string `json:"annotations"`
	} `json:"dialect"`
}

func decodeFluxRequest(t *testing.T, body string) fluxRequest {
	t.Helper()
	var req fluxRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("decode flux request: %v (body=%q)", err, body)
	}
	return req
}

func checkFluxDialect(t *testing.T, req fluxRequest) {
	t.Helper()
	if !req.Dialect.Header || req.Dialect.Delimiter != "," {
		t.Errorf("flux dialect = %+v, want header=true delimiter=\",\"", req.Dialect)
	}
	if got := strings.Join(req.Dialect.Annotations, ","); got != "datatype,group,default" {
		t.Errorf("flux annotations = %q, want datatype,group,default", got)
	}
}

func TestHealth(t *testing.T) {
	ctx := context.Background()

	t.Run("503 with valid health JSON still returns data", func(t *testing.T) {
		srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"name":"influxdb","message":"degraded","status":"fail","checks":[{"name":"disk","status":"fail","message":"disk full"}],"version":"2.7.11","commit":"abc123"}`)
		})
		m := NewManager(nil)
		t.Cleanup(m.Close)
		cfg := mustConfig(t, srv, "health-503", "team")
		h, err := m.Health(ctx, cfg)
		if err != nil {
			t.Fatalf("Health() error = %v, want nil (503 with JSON should be returned)", err)
		}
		if h.Name != "influxdb" || h.Message != "degraded" || h.Status != "fail" ||
			h.Version != "2.7.11" || h.Commit != "abc123" {
			t.Errorf("Health() = %+v", h)
		}
		if len(h.Checks) != 1 || h.Checks[0].Name != "disk" || h.Checks[0].Status != "fail" || h.Checks[0].Message != "disk full" {
			t.Errorf("Health().Checks = %+v", h.Checks)
		}
		calls := log.all()
		if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/health" {
			t.Fatalf("health requests = %+v", calls)
		}
		if got := calls[0].Header.Get("Authorization"); got != "Token test-token" {
			t.Errorf("Authorization = %q, want Token test-token", got)
		}
	})

	t.Run("200 without checks yields non-nil empty checks", func(t *testing.T) {
		srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			fakeJSON(w, http.StatusOK, map[string]any{"name": "influxdb", "status": "pass", "version": "2.7.11"})
		})
		m := NewManager(nil)
		t.Cleanup(m.Close)
		h, err := m.Health(ctx, mustConfig(t, srv, "health-200", "team"))
		if err != nil {
			t.Fatalf("Health() error = %v", err)
		}
		if h.Checks == nil {
			t.Error("Health().Checks = nil, want empty slice (JSON should be [])")
		}
		if len(h.Checks) != 0 || h.Status != "pass" {
			t.Errorf("Health() = %+v", h)
		}
	})

	t.Run("503 plain text yields error", func(t *testing.T) {
		srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "service unavailable\n")
		})
		m := NewManager(nil)
		t.Cleanup(m.Close)
		_, err := m.Health(ctx, mustConfig(t, srv, "health-503-text", "team"))
		if err == nil || !strings.Contains(err.Error(), "influxdb: health check failed: invalid JSON response (HTTP 503)") {
			t.Errorf("Health() error = %v, want invalid JSON response error for non-JSON 503", err)
		}
	})

	t.Run("invalid JSON yields error", func(t *testing.T) {
		srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "not-json")
		})
		m := NewManager(nil)
		t.Cleanup(m.Close)
		_, err := m.Health(ctx, mustConfig(t, srv, "health-bad-json", "team"))
		if err == nil || !strings.Contains(err.Error(), "influxdb: health check failed: invalid JSON response (HTTP 200)") {
			t.Errorf("Health() error = %v, want invalid JSON response error", err)
		}
	})
}

func TestResolveOrgPagination(t *testing.T) {
	ctx := context.Background()
	page1 := make([]influxOrg, 0, 100)
	for i := 0; i < 100; i++ {
		page1 = append(page1, influxOrg{ID: fmt.Sprintf("id-%03d", i), Name: fmt.Sprintf("org-%03d", i)})
	}
	// 第一页只有一个大小写不敏感候选；第二页才出现精确匹配，应返回精确匹配的 ID。
	page1[7] = influxOrg{ID: "folded-id", Name: "wantedorg"}
	page2 := []influxOrg{{ID: "exact-id", Name: "WantedOrg"}, {ID: "tail-id", Name: "tail"}}

	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/orgs" {
			http.NotFound(w, r)
			return
		}
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		switch off {
		case 0:
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: page1})
		case 100:
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: page2})
		default:
			t.Errorf("unexpected orgs offset %d", off)
			fakeJSON(w, http.StatusOK, influxOrgsResponse{})
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "org-page", "WantedOrg")
	c, err := buildClient(cfg, nil)
	if err != nil {
		t.Fatalf("buildClient: %v", err)
	}
	t.Cleanup(c.closeIdle)

	id, err := c.resolveOrg(ctx, "WantedOrg")
	if err != nil {
		t.Fatalf("resolveOrg() error = %v", err)
	}
	if id != "exact-id" {
		t.Errorf("resolveOrg() = %q, want exact-id (exact match should win over folded candidate)", id)
	}
	calls := log.all()
	if len(calls) != 2 {
		t.Fatalf("orgs request count = %d, want 2: %+v", len(calls), calls)
	}
	for i, wantOffset := range []string{"0", "100"} {
		if got := calls[i].Query.Get("offset"); got != wantOffset {
			t.Errorf("orgs call %d offset = %q, want %q", i, got, wantOffset)
		}
		if got := calls[i].Query.Get("limit"); got != "100" {
			t.Errorf("orgs call %d limit = %q, want 100", i, got)
		}
		if got := calls[i].Header.Get("Authorization"); got != "Token test-token" {
			t.Errorf("orgs call %d Authorization = %q", i, got)
		}
	}
}

func TestResolveOrgCaseInsensitiveFallbackAndNotFound(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/orgs" {
			http.NotFound(w, r)
			return
		}
		fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "folded-id", Name: "WantedOrg"}}})
	})
	cfg := mustConfig(t, srv, "org-fold", "wantedorg")
	c, err := buildClient(cfg, nil)
	if err != nil {
		t.Fatalf("buildClient: %v", err)
	}
	t.Cleanup(c.closeIdle)

	id, err := c.resolveOrg(ctx, "wantedorg")
	if err != nil {
		t.Fatalf("resolveOrg(case-insensitive) error = %v", err)
	}
	if id != "folded-id" {
		t.Errorf("resolveOrg(case-insensitive) = %q, want folded-id", id)
	}

	_, err = c.resolveOrg(ctx, "missing")
	if err == nil || err.Error() != `influxdb: organization "missing" not found` {
		t.Errorf("resolveOrg(missing) error = %v", err)
	}

	if _, err := c.resolveOrg(ctx, "   "); !errors.Is(err, ErrOrganizationRequired) {
		t.Errorf("resolveOrg(blank) error = %v, want ErrOrganizationRequired", err)
	}
}

func TestResolveOrgPageLimit(t *testing.T) {
	ctx := context.Background()
	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		orgs := make([]influxOrg, 0, 100)
		for i := 0; i < 100; i++ {
			orgs = append(orgs, influxOrg{ID: fmt.Sprintf("id-%d-%d", off, i), Name: fmt.Sprintf("org-%d-%d", off, i)})
		}
		fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: orgs})
	})
	cfg := mustConfig(t, srv, "org-limit", "nobody")
	c, err := buildClient(cfg, nil)
	if err != nil {
		t.Fatalf("buildClient: %v", err)
	}
	t.Cleanup(c.closeIdle)

	_, err = c.resolveOrg(ctx, "absent")
	if err == nil || err.Error() != "influxdb: list organizations exceeded 100 pages" {
		t.Errorf("resolveOrg() error = %v, want page limit error", err)
	}
	if got := len(log.all()); got != 100 {
		t.Errorf("orgs request count = %d, want 100 (page limit)", got)
	}
}

func TestRetentionSecondsOf(t *testing.T) {
	tests := []struct {
		name  string
		rules []influxRetentionRule
		want  int64
	}{
		{"nil rules", nil, 0},
		{"expire max wins", []influxRetentionRule{{Type: "expire", EverySeconds: 60}, {Type: "expire", EverySeconds: 300}, {Type: "inactive", EverySeconds: 10}}, 300},
		{"type case and spaces", []influxRetentionRule{{Type: " EXPIRE ", EverySeconds: 120}}, 120},
		{"zero expire means infinite", []influxRetentionRule{{Type: "expire", EverySeconds: 0}}, 0},
		{"non expire ignored", []influxRetentionRule{{Type: "inactive", EverySeconds: 999}}, 0},
		{"negative ignored", []influxRetentionRule{{Type: "expire", EverySeconds: -5}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := retentionSecondsOf(tt.rules); got != tt.want {
				t.Errorf("retentionSecondsOf(%+v) = %d, want %d", tt.rules, got, tt.want)
			}
		})
	}
}

func TestBucketsPaginationSortAndRetention(t *testing.T) {
	ctx := context.Background()
	firstPage := make([]influxBucket, 0, 100)
	for i := 0; i < 100; i++ {
		firstPage = append(firstPage, influxBucket{
			ID:    fmt.Sprintf("foreign-%03d", i),
			OrgID: "other-org",
			Type:  "user",
			Name:  fmt.Sprintf("foreign-%03d", i),
		})
	}
	secondPage := []influxBucket{
		{
			ID:             "b-z",
			OrgID:          "org-1",
			Type:           "user",
			Name:           "zeta",
			Description:    "主 bucket",
			RetentionRules: []influxRetentionRule{{Type: "expire", EverySeconds: 3600}, {Type: "expire", EverySeconds: 7200}},
			CreatedAt:      "2026-01-02T03:04:05Z",
		},
		{
			ID:             "b-a",
			OrgID:          "org-1",
			Type:           "system",
			Name:           "alpha",
			RetentionRules: []influxRetentionRule{{Type: "expire", EverySeconds: 0}},
			CreatedAt:      "2025-12-01T00:00:00Z",
		},
		{
			ID:        "b-m",
			OrgID:     "org-1",
			Type:      "user",
			Name:      "mid",
			CreatedAt: "2026-01-01T00:00:00Z",
		},
	}
	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/buckets":
			q := r.URL.Query()
			if got := q.Get("orgID"); got != "org-1" {
				t.Errorf("buckets orgID = %q, want org-1", got)
			}
			off, _ := strconv.Atoi(q.Get("offset"))
			switch off {
			case 0:
				fakeJSON(w, http.StatusOK, influxBucketsResponse{Buckets: firstPage})
			case 100:
				fakeJSON(w, http.StatusOK, influxBucketsResponse{Buckets: secondPage})
			default:
				t.Errorf("unexpected buckets offset %d", off)
				fakeJSON(w, http.StatusOK, influxBucketsResponse{})
			}
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "buckets-page", "team")
	buckets, err := m.Buckets(ctx, cfg)
	if err != nil {
		t.Fatalf("Buckets() error = %v", err)
	}
	gotNames := make([]string, 0, len(buckets))
	for _, b := range buckets {
		gotNames = append(gotNames, b.Name)
	}
	if got := strings.Join(gotNames, ","); got != "alpha,mid,zeta" {
		t.Fatalf("bucket names = %q, want alpha,mid,zeta (foreign org buckets filtered, sorted by name)", got)
	}
	if buckets[0].RetentionSeconds != 0 || buckets[1].RetentionSeconds != 0 || buckets[2].RetentionSeconds != 7200 {
		t.Errorf("retentionSeconds = %d,%d,%d; want 0,0,7200 (max expire rule)",
			buckets[0].RetentionSeconds, buckets[1].RetentionSeconds, buckets[2].RetentionSeconds)
	}
	zeta := buckets[2]
	if zeta.ID != "b-z" || zeta.OrgID != "org-1" || zeta.Type != "user" || zeta.Description != "主 bucket" ||
		zeta.CreatedAt != "2026-01-02T03:04:05Z" {
		t.Errorf("zeta mapping = %+v", zeta)
	}
	bucketCalls := log.forPath("/api/v2/buckets")
	if len(bucketCalls) != 2 {
		t.Fatalf("buckets request count = %d, want 2", len(bucketCalls))
	}
	if got := bucketCalls[0].Query.Get("offset"); got != "0" {
		t.Errorf("first buckets offset = %q, want 0", got)
	}
	if got := bucketCalls[1].Query.Get("offset"); got != "100" {
		t.Errorf("second buckets offset = %q, want 100", got)
	}
	for i, c := range bucketCalls {
		if got := c.Query.Get("limit"); got != "100" {
			t.Errorf("buckets call %d limit = %q, want 100", i, got)
		}
	}
}

func TestBucketsEmptyReturnsNonNilSlice(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/buckets":
			fakeJSON(w, http.StatusOK, influxBucketsResponse{Buckets: []influxBucket{}})
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	out, err := m.Buckets(ctx, mustConfig(t, srv, "buckets-empty", "team"))
	if err != nil {
		t.Fatalf("Buckets() error = %v", err)
	}
	if out == nil {
		t.Fatal("Buckets() = nil, want non-nil empty slice")
	}
	if len(out) != 0 {
		t.Errorf("len(Buckets()) = %d, want 0", len(out))
	}
}

func TestCreateBucket(t *testing.T) {
	ctx := context.Background()
	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-9", Name: "team"}}})
		case "/api/v2/buckets":
			if r.Method != http.MethodPost {
				t.Errorf("buckets method = %s, want POST", r.Method)
			}
			fakeJSON(w, http.StatusCreated, map[string]any{"id": "new-bucket"})
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "create-bucket", "team")

	if err := m.CreateBucket(ctx, cfg, CreateBucketRequest{Name: "  metrics  ", RetentionSeconds: 3600, Description: "主要指标"}); err != nil {
		t.Fatalf("CreateBucket() error = %v", err)
	}
	posts := log.forPath("/api/v2/buckets")
	if len(posts) != 1 {
		t.Fatalf("create bucket request count = %d, want 1", len(posts))
	}
	if posts[0].Method != http.MethodPost {
		t.Errorf("create bucket method = %s, want POST", posts[0].Method)
	}
	if got := posts[0].Header.Get("Authorization"); got != "Token test-token" {
		t.Errorf("create bucket Authorization = %q", got)
	}
	if got := posts[0].Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("create bucket Content-Type = %q, want application/json", got)
	}
	var body struct {
		OrgID          string                `json:"orgID"`
		Name           string                `json:"name"`
		Description    string                `json:"description"`
		RetentionRules []influxRetentionRule `json:"retentionRules"`
	}
	if err := json.Unmarshal([]byte(posts[0].Body), &body); err != nil {
		t.Fatalf("decode create bucket body: %v (body=%q)", err, posts[0].Body)
	}
	if body.OrgID != "org-9" || body.Name != "metrics" || body.Description != "主要指标" {
		t.Errorf("create bucket body = %+v", body)
	}
	if len(body.RetentionRules) != 1 || body.RetentionRules[0].Type != "expire" || body.RetentionRules[0].EverySeconds != 3600 {
		t.Errorf("create bucket retentionRules = %+v, want [{expire 3600}]", body.RetentionRules)
	}

	// 0 表示永久保留：不应发送 retentionRules（也不发空 description）。
	if err := m.CreateBucket(ctx, cfg, CreateBucketRequest{Name: "forever"}); err != nil {
		t.Fatalf("CreateBucket(0 retention) error = %v", err)
	}
	posts = log.forPath("/api/v2/buckets")
	if len(posts) != 2 {
		t.Fatalf("create bucket request count = %d, want 2", len(posts))
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(posts[1].Body), &raw); err != nil {
		t.Fatalf("decode raw create bucket body: %v", err)
	}
	if _, ok := raw["retentionRules"]; ok {
		t.Errorf("retentionSeconds=0 should omit retentionRules, body = %s", posts[1].Body)
	}
	if _, ok := raw["description"]; ok {
		t.Errorf("empty description should be omitted, body = %s", posts[1].Body)
	}
	if string(raw["name"]) != `"forever"` || string(raw["orgID"]) != `"org-9"` {
		t.Errorf("create bucket body = %s", posts[1].Body)
	}
}

func TestCreateBucketError(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/buckets":
			fakeJSON(w, http.StatusUnprocessableEntity, map[string]any{"code": "invalid", "message": "bucket already exists"})
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	err := m.CreateBucket(ctx, mustConfig(t, srv, "create-bucket-err", "team"), CreateBucketRequest{Name: "metrics"})
	if err == nil || err.Error() != "influxdb: create bucket failed: bucket already exists" {
		t.Errorf("CreateBucket() error = %v", err)
	}
}

func TestMeasurements(t *testing.T) {
	ctx := context.Background()
	bucket := "my\"bucket\nline"
	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/query":
			_, _ = io.WriteString(w, annotatedValueCSV("cpu", "mem", "cpu", "", "disk"))
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "measurements", "team")
	values, err := m.Measurements(ctx, cfg, "  "+bucket+"  ")
	if err != nil {
		t.Fatalf("Measurements() error = %v", err)
	}
	if values == nil {
		t.Fatal("Measurements() = nil, want non-nil empty/values slice")
	}
	if got := strings.Join(values, ","); got != "cpu,disk,mem" {
		t.Errorf("Measurements() = %v, want sorted unique [cpu disk mem]", values)
	}
	queries := log.forPath("/api/v2/query")
	if len(queries) != 1 {
		t.Fatalf("query request count = %d, want 1", len(queries))
	}
	q := queries[0]
	if q.Method != http.MethodPost {
		t.Errorf("query method = %s, want POST", q.Method)
	}
	if got := q.Query.Get("org"); got != "org-1" {
		t.Errorf("query org = %q, want org-1 (resolved org ID)", got)
	}
	if got := q.Header.Get("Accept"); got != "application/csv" {
		t.Errorf("query Accept = %q, want application/csv", got)
	}
	if got := q.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("query Content-Type = %q, want application/json", got)
	}
	if got := q.Header.Get("Authorization"); got != "Token test-token" {
		t.Errorf("query Authorization = %q", got)
	}
	req := decodeFluxRequest(t, q.Body)
	checkFluxDialect(t, req)
	wantFlux := "import \"influxdata/influxdb/schema\"\n\nschema.measurements(bucket: " + strconv.Quote(bucket) + ", start: -100y)"
	if req.Query != wantFlux {
		t.Errorf("measurements flux =\n%q\nwant\n%q", req.Query, wantFlux)
	}
}

func TestMeasurementsEmptyResult(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/query":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	values, err := m.Measurements(ctx, mustConfig(t, srv, "measurements-empty", "team"), "b")
	if err != nil {
		t.Fatalf("Measurements(empty) error = %v", err)
	}
	if values == nil {
		t.Fatal("Measurements(empty) = nil, want non-nil empty slice")
	}
	if len(values) != 0 {
		t.Errorf("Measurements(empty) = %v, want []", values)
	}
}

func TestSchema(t *testing.T) {
	ctx := context.Background()
	bucket := " my\"bucket\nline "
	measurement := " cpu \"load\"\n2 "
	trimmedBucket := strings.TrimSpace(bucket)
	trimmedMeasurement := strings.TrimSpace(measurement)
	fieldsCSV := annotatedValueCSV("usage", "active", "usage", "", "_internal")
	tagsCSV := annotatedValueCSV("host", "_start", "zone", "host", "_field")
	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/query":
			body, _ := io.ReadAll(r.Body)
			var req fluxRequest
			_ = json.Unmarshal(body, &req)
			switch {
			case strings.Contains(req.Query, "schema.measurementFieldKeys("):
				_, _ = io.WriteString(w, fieldsCSV)
			case strings.Contains(req.Query, "schema.measurementTagKeys("):
				_, _ = io.WriteString(w, tagsCSV)
			default:
				t.Errorf("unexpected schema query: %s", req.Query)
				_, _ = io.WriteString(w, annotatedValueCSV())
			}
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "schema", "team")
	got, err := m.Schema(ctx, cfg, bucket, measurement)
	if err != nil {
		t.Fatalf("Schema() error = %v", err)
	}
	if got == nil {
		t.Fatal("Schema() = nil")
	}
	if got.Measurement != trimmedMeasurement {
		t.Errorf("Schema().Measurement = %q, want %q", got.Measurement, trimmedMeasurement)
	}
	if got.Fields == nil || strings.Join(got.Fields, ",") != "active,usage" {
		t.Errorf("Schema().Fields = %v, want sorted unique [active usage] with internal _ keys filtered", got.Fields)
	}
	if got.Tags == nil || strings.Join(got.Tags, ",") != "host,zone" {
		t.Errorf("Schema().Tags = %v, want sorted unique [host zone] with internal _ keys filtered", got.Tags)
	}
	queries := log.forPath("/api/v2/query")
	if len(queries) != 2 {
		t.Fatalf("schema query count = %d, want 2 (field keys then tag keys)", len(queries))
	}
	prefix := "import \"influxdata/influxdb/schema\"\n\n"
	wantFields := prefix + fmt.Sprintf("schema.measurementFieldKeys(bucket: %s, measurement: %s, start: -100y)", strconv.Quote(trimmedBucket), strconv.Quote(trimmedMeasurement))
	wantTags := prefix + fmt.Sprintf("schema.measurementTagKeys(bucket: %s, measurement: %s, start: -100y)", strconv.Quote(trimmedBucket), strconv.Quote(trimmedMeasurement))
	for i, want := range []string{wantFields, wantTags} {
		req := decodeFluxRequest(t, queries[i].Body)
		checkFluxDialect(t, req)
		if req.Query != want {
			t.Errorf("schema query %d =\n%q\nwant\n%q", i, req.Query, want)
		}
		if got := queries[i].Query.Get("org"); got != "org-1" {
			t.Errorf("schema query %d org = %q, want org-1", i, got)
		}
	}
	// 每次 Query 都重新解析 org（这里共 2 次），未依赖陈旧缓存。
	if got := len(log.forPath("/api/v2/orgs")); got != 2 {
		t.Errorf("orgs request count = %d, want 2", got)
	}
}

func TestSchemaEmptyResult(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/query":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	got, err := m.Schema(ctx, mustConfig(t, srv, "schema-empty", "team"), "b", "m")
	if err != nil {
		t.Fatalf("Schema(empty) error = %v", err)
	}
	if got == nil {
		t.Fatal("Schema(empty) = nil")
	}
	if got.Fields == nil || len(got.Fields) != 0 {
		t.Errorf("Schema(empty).Fields = %v, want non-nil []", got.Fields)
	}
	if got.Tags == nil || len(got.Tags) != 0 {
		t.Errorf("Schema(empty).Tags = %v, want non-nil []", got.Tags)
	}
	if got.Measurement != "m" {
		t.Errorf("Schema(empty).Measurement = %q, want m", got.Measurement)
	}
}

func TestWrite(t *testing.T) {
	ctx := context.Background()
	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/write":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "write", "team")
	data := "cpu,host=a usage=1 1700000000000000000\n\nmem,host=a used=2 1700000000000000000"
	if err := m.Write(ctx, cfg, WriteRequest{Bucket: "  telemetry  ", Data: data}); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	writes := log.forPath("/api/v2/write")
	if len(writes) != 1 {
		t.Fatalf("write request count = %d, want 1", len(writes))
	}
	w := writes[0]
	if w.Method != http.MethodPost {
		t.Errorf("write method = %s, want POST", w.Method)
	}
	if got := w.Query.Get("org"); got != "org-1" {
		t.Errorf("write org = %q, want org-1", got)
	}
	if got := w.Query.Get("bucket"); got != "telemetry" {
		t.Errorf("write bucket = %q, want telemetry (trimmed)", got)
	}
	if got := w.Query.Get("precision"); got != "ns" {
		t.Errorf("write precision = %q, want ns (default)", got)
	}
	if got := w.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("write Content-Type = %q, want text/plain; charset=utf-8", got)
	}
	if got := w.Header.Get("Authorization"); got != "Token test-token" {
		t.Errorf("write Authorization = %q", got)
	}
	wantBody := "cpu,host=a usage=1 1700000000000000000\n\nmem,host=a used=2 1700000000000000000\n"
	if w.Body != wantBody {
		t.Errorf("write body = %q, want %q (one trailing newline, internal blank line preserved)", w.Body, wantBody)
	}

	if err := m.Write(ctx, cfg, WriteRequest{Bucket: "telemetry", Data: "m v=1", Precision: "s"}); err != nil {
		t.Fatalf("Write(precision=s) error = %v", err)
	}
	writes = log.forPath("/api/v2/write")
	if len(writes) != 2 {
		t.Fatalf("write request count = %d, want 2", len(writes))
	}
	if got := writes[1].Query.Get("precision"); got != "s" {
		t.Errorf("write precision = %q, want s", got)
	}
	if got := writes[1].Body; got != "m v=1\n" {
		t.Errorf("write body = %q, want %q", got, "m v=1\n")
	}
}

func TestWriteError(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/write":
			fakeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": "unable to parse line protocol: bad"})
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	err := m.Write(ctx, mustConfig(t, srv, "write-err", "team"), WriteRequest{Bucket: "b", Data: "bad"})
	if err == nil || err.Error() != "influxdb: write failed: unable to parse line protocol: bad" {
		t.Errorf("Write() error = %v", err)
	}
}

func TestDelete(t *testing.T) {
	ctx := context.Background()
	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/delete":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "delete", "team")
	req := DeleteRequest{
		Bucket:    " telemetry ",
		Start:     " 2026-01-01T00:00:00Z ",
		Stop:      " 2026-02-01T00:00:00Z ",
		Predicate: ` host="a" `,
	}
	if err := m.Delete(ctx, cfg, req); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	calls := log.forPath("/api/v2/delete")
	if len(calls) != 1 {
		t.Fatalf("delete request count = %d, want 1", len(calls))
	}
	c := calls[0]
	if c.Method != http.MethodPost {
		t.Errorf("delete method = %s, want POST", c.Method)
	}
	if got := c.Query.Get("org"); got != "org-1" {
		t.Errorf("delete org = %q, want org-1", got)
	}
	if got := c.Query.Get("bucket"); got != "telemetry" {
		t.Errorf("delete bucket = %q, want telemetry (trimmed)", got)
	}
	if got := c.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("delete Content-Type = %q, want application/json", got)
	}
	if got := c.Header.Get("Authorization"); got != "Token test-token" {
		t.Errorf("delete Authorization = %q", got)
	}
	var body struct {
		Start     string `json:"start"`
		Stop      string `json:"stop"`
		Predicate string `json:"predicate"`
	}
	if err := json.Unmarshal([]byte(c.Body), &body); err != nil {
		t.Fatalf("decode delete body: %v (body=%q)", err, c.Body)
	}
	if body.Start != "2026-01-01T00:00:00Z" || body.Stop != "2026-02-01T00:00:00Z" || body.Predicate != `host="a"` {
		t.Errorf("delete body = %+v", body)
	}

	if err := m.Delete(ctx, cfg, DeleteRequest{Bucket: "b", Start: "2026-01-01T00:00:00Z", Stop: "2026-01-02T00:00:00Z"}); err != nil {
		t.Fatalf("Delete(no predicate) error = %v", err)
	}
	calls = log.forPath("/api/v2/delete")
	if len(calls) != 2 {
		t.Fatalf("delete request count = %d, want 2", len(calls))
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(calls[1].Body), &raw); err != nil {
		t.Fatalf("decode raw delete body: %v", err)
	}
	if _, ok := raw["predicate"]; ok {
		t.Errorf("empty predicate should be omitted, body = %s", calls[1].Body)
	}
}

func TestDeleteError(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/delete":
			fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid predicate syntax"})
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	err := m.Delete(ctx, mustConfig(t, srv, "delete-err", "team"), DeleteRequest{Bucket: "b", Start: "2026-01-01T00:00:00Z", Stop: "2026-01-02T00:00:00Z"})
	if err == nil || err.Error() != "influxdb: delete failed: invalid predicate syntax" {
		t.Errorf("Delete() error = %v", err)
	}
}

func TestValidationErrors(t *testing.T) {
	ctx := context.Background()
	cfg := &conn.ConnConfig{
		ID: "validation", Type: conn.TypeInfluxDB, Host: "127.0.0.1", Port: 1,
		Password: "x", Extra: map[string]string{"org": "team"},
	}
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cases := []struct {
		name string
		call func() error
		want string
	}{
		{"create bucket blank name", func() error {
			return m.CreateBucket(ctx, cfg, CreateBucketRequest{Name: "  "})
		}, "influxdb: bucket name is required"},
		{"create bucket negative retention", func() error {
			return m.CreateBucket(ctx, cfg, CreateBucketRequest{Name: "b", RetentionSeconds: -1})
		}, "influxdb: retentionSeconds must be >= 0"},
		{"measurements blank bucket", func() error {
			_, err := m.Measurements(ctx, cfg, "  ")
			return err
		}, "influxdb: bucket is required"},
		{"schema blank bucket", func() error {
			_, err := m.Schema(ctx, cfg, " ", "m")
			return err
		}, "influxdb: bucket is required"},
		{"schema blank measurement", func() error {
			_, err := m.Schema(ctx, cfg, "b", " ")
			return err
		}, "influxdb: measurement is required"},
		{"query blank", func() error {
			_, err := m.Query(ctx, cfg, " \n ")
			return err
		}, "influxdb: query is required"},
		{"write blank bucket", func() error {
			return m.Write(ctx, cfg, WriteRequest{Bucket: " ", Data: "m v=1"})
		}, "influxdb: bucket is required"},
		{"write blank data", func() error {
			return m.Write(ctx, cfg, WriteRequest{Bucket: "b", Data: " \n "})
		}, "influxdb: data is required"},
		{"write bad precision", func() error {
			return m.Write(ctx, cfg, WriteRequest{Bucket: "b", Data: "m v=1", Precision: "m"})
		}, `influxdb: invalid precision "m" (allowed: ns, us, ms, s)`},
		{"delete blank bucket", func() error {
			return m.Delete(ctx, cfg, DeleteRequest{Bucket: " ", Start: "s", Stop: "e"})
		}, "influxdb: bucket is required"},
		{"delete blank start", func() error {
			return m.Delete(ctx, cfg, DeleteRequest{Bucket: "b", Start: " ", Stop: "e"})
		}, "influxdb: start is required"},
		{"delete blank stop", func() error {
			return m.Delete(ctx, cfg, DeleteRequest{Bucket: "b", Start: "s", Stop: " "})
		}, "influxdb: stop is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil {
				t.Fatalf("got nil error, want %q", tc.want)
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("error type = %T, want *ValidationError", err)
			}
			if err.Error() != tc.want {
				t.Errorf("error = %q, want %q", err.Error(), tc.want)
			}
		})
	}
}

func TestNormalizeHelpers(t *testing.T) {
	lineCases := []struct{ in, want string }{
		{"a b=1", "a b=1\n"},
		{"a b=1\n", "a b=1\n"},
		{"a b=1\r\n\r\n", "a b=1\n"},
		{"a b=1\r\nc d=2\r\n", "a b=1\nc d=2\n"},
		{"a b=1\rc d=2\r", "a b=1\nc d=2\n"},
		{"a b=1\n\nc d=2", "a b=1\n\nc d=2\n"},
		{"  a b=1  \n", "  a b=1  \n"},
	}
	for _, tc := range lineCases {
		if got := normalizeLineProtocol(tc.in); got != tc.want {
			t.Errorf("normalizeLineProtocol(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, p := range []string{"ns", "us", "ms", "s"} {
		if got, err := normalizePrecision(p); err != nil || got != p {
			t.Errorf("normalizePrecision(%q) = %q,%v; want %q,nil", p, got, err, p)
		}
	}
	if got, err := normalizePrecision(""); err != nil || got != "ns" {
		t.Errorf("normalizePrecision(\"\") = %q,%v; want ns,nil", got, err)
	}
	if _, err := normalizePrecision("m"); err == nil || err.Error() != `influxdb: invalid precision "m" (allowed: ns, us, ms, s)` {
		t.Errorf("normalizePrecision(\"m\") error = %v", err)
	}
}

func TestTestConnection(t *testing.T) {
	ctx := context.Background()

	t.Run("success validates health, org and bucket permission without caching", func(t *testing.T) {
		srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/health":
				fakeJSON(w, http.StatusOK, map[string]any{"name": "influxdb", "message": "ready", "status": "pass", "version": "2.7.11", "commit": "abc"})
			case "/api/v2/orgs":
				fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
			case "/api/v2/buckets":
				q := r.URL.Query()
				if got := q.Get("limit"); got != "1" {
					t.Errorf("test connection buckets limit = %q, want 1", got)
				}
				if got := q.Get("offset"); got != "0" {
					t.Errorf("test connection buckets offset = %q, want 0", got)
				}
				if got := q.Get("orgID"); got != "org-1" {
					t.Errorf("test connection buckets orgID = %q, want org-1", got)
				}
				fakeJSON(w, http.StatusOK, influxBucketsResponse{Buckets: []influxBucket{}})
			default:
				http.NotFound(w, r)
			}
		})
		m := NewManager(nil)
		t.Cleanup(m.Close)
		cfg := mustConfig(t, srv, "testconn-success", "team")
		if err := m.TestConnection(ctx, cfg); err != nil {
			t.Fatalf("TestConnection() error = %v", err)
		}
		if len(m.clients) != 0 {
			t.Errorf("TestConnection polluted manager cache: %d entries", len(m.clients))
		}
		calls := log.all()
		if len(calls) != 3 {
			t.Fatalf("TestConnection call count = %d, want 3 (health, orgs, buckets)", len(calls))
		}
		wantPaths := []string{"/health", "/api/v2/orgs", "/api/v2/buckets"}
		for i, want := range wantPaths {
			if calls[i].Path != want {
				t.Errorf("call %d path = %q, want %q", i, calls[i].Path, want)
			}
		}
		for _, path := range []string{"/api/v2/orgs", "/api/v2/buckets"} {
			got := log.forPath(path)[0].Header.Get("Authorization")
			if got != "Token test-token" {
				t.Errorf("%s Authorization = %q, want Token test-token", path, got)
			}
		}
	})

	passHealth := func(w http.ResponseWriter, r *http.Request) {
		fakeJSON(w, http.StatusOK, map[string]any{"status": "pass", "message": "ready", "version": "2.7.11"})
	}
	tests := []struct {
		name     string
		org      string
		handle   func(w http.ResponseWriter, r *http.Request)
		wantErr  string
		wantCall bool
	}{
		{
			name: "missing org fails before HTTP",
			org:  "",
			handle: func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("unexpected request with empty org: %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
			},
			wantErr: "influxdb: organization is required",
		},
		{
			name: "health 503 status fail is unhealthy",
			org:  "team",
			handle: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/health" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				fakeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "fail", "message": "degraded by disk pressure"})
			},
			wantErr:  "influxdb: unhealthy: degraded by disk pressure",
			wantCall: true,
		},
		{
			name: "organization not found",
			org:  "team",
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/health":
					passHealth(w, r)
				case "/api/v2/orgs":
					fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{}})
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			},
			wantErr:  `influxdb: organization "team" not found`,
			wantCall: true,
		},
		{
			name: "token rejected on orgs",
			org:  "team",
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/health":
					passHealth(w, r)
				case "/api/v2/orgs":
					fakeJSON(w, http.StatusUnauthorized, map[string]any{"code": "unauthorized", "message": "unauthorized access"})
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			},
			wantErr:  "influxdb: list organizations failed: unauthorized access",
			wantCall: true,
		},
		{
			name: "token lacks bucket permission",
			org:  "team",
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/health":
					passHealth(w, r)
				case "/api/v2/orgs":
					fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
				case "/api/v2/buckets":
					fakeJSON(w, http.StatusForbidden, map[string]any{"code": "forbidden", "message": "insufficient permissions for bucket"})
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			},
			wantErr:  "influxdb: list buckets failed: insufficient permissions for bucket",
			wantCall: true,
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, log := startRecorder(t, tt.handle)
			m := NewManager(nil)
			t.Cleanup(m.Close)
			cfg := mustConfig(t, srv, fmt.Sprintf("testconn-err-%d", i), tt.org)
			err := m.TestConnection(ctx, cfg)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("TestConnection() error = %v, want %q", err, tt.wantErr)
			}
			if !tt.wantCall && len(log.all()) != 0 {
				t.Errorf("TestConnection made %d HTTP calls, want 0", len(log.all()))
			}
		})
	}
}

func TestManagerCacheInvalidateAndClose(t *testing.T) {
	ctx := context.Background()
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			fakeJSON(w, http.StatusOK, map[string]any{"status": "pass"})
			return
		}
		http.NotFound(w, r)
	})
	m := NewManager(nil)
	cfg1 := mustConfig(t, srv, "cache-c1", "team")
	cfg10 := mustConfig(t, srv, "cache-c10", "team")
	cfgUncached := mustConfig(t, srv, "", "team")

	if _, err := m.Health(ctx, cfg1); err != nil {
		t.Fatalf("Health(cfg1) error = %v", err)
	}
	if _, err := m.Health(ctx, cfg1); err != nil {
		t.Fatalf("Health(cfg1) second error = %v", err)
	}
	if len(m.clients) != 1 {
		t.Fatalf("len(m.clients) after two calls = %d, want 1 (reused)", len(m.clients))
	}
	key1 := cacheKeyOf(cfg1)
	first := m.clients[key1]

	if _, err := m.Health(ctx, cfg10); err != nil {
		t.Fatalf("Health(cfg10) error = %v", err)
	}
	if len(m.clients) != 2 {
		t.Fatalf("len(m.clients) = %d, want 2 (ID prefix must not collide)", len(m.clients))
	}

	// Invalidate("cache-c1") 只清 cache-c1#*，不能误伤 cache-c10#*。
	m.Invalidate("cache-c1")
	if len(m.clients) != 1 {
		t.Fatalf("len(m.clients) after Invalidate(cache-c1) = %d, want 1", len(m.clients))
	}
	if _, ok := m.clients[key1]; ok {
		t.Error("cache-c1 client still cached after Invalidate")
	}
	if m.clients[cacheKeyOf(cfg10)] == nil {
		t.Error("Invalidate(cache-c1) evicted cache-c10 client")
	}

	if _, err := m.Health(ctx, cfg1); err != nil {
		t.Fatalf("Health(cfg1) after Invalidate error = %v", err)
	}
	if len(m.clients) != 2 {
		t.Fatalf("len(m.clients) after rebuild = %d, want 2", len(m.clients))
	}
	if m.clients[key1] == first {
		t.Error("expected a new client after Invalidate")
	}

	// 空 ID 永不进入缓存。
	if _, err := m.Health(ctx, cfgUncached); err != nil {
		t.Fatalf("Health(cfgUncached) error = %v", err)
	}
	if len(m.clients) != 2 {
		t.Errorf("len(m.clients) after uncached call = %d, want 2", len(m.clients))
	}

	m.Close()
	if len(m.clients) != 0 {
		t.Errorf("len(m.clients) after Close = %d, want 0", len(m.clients))
	}
	m.Close() // 可重复调用
	if _, err := m.Health(ctx, cfg1); err != nil {
		t.Fatalf("Health(cfg1) after Close error = %v (manager should remain reusable)", err)
	}
	if len(m.clients) != 1 {
		t.Errorf("len(m.clients) after reuse post-Close = %d, want 1", len(m.clients))
	}
	t.Cleanup(m.Close)
}

func TestInvalidateAndCloseReleaseIdleConnections(t *testing.T) {
	ctx := context.Background()
	var closed atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fakeJSON(w, http.StatusOK, map[string]any{"status": "pass"})
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)

	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "cache-idle-conn", "team")
	waitClosed := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if closed.Load() >= want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %d closed server connections, got %d", want, closed.Load())
	}

	if _, err := m.Health(ctx, cfg); err != nil {
		t.Fatalf("Health() error = %v", err)
	}
	m.Invalidate(cfg.ID)
	waitClosed(1)

	if _, err := m.Health(ctx, cfg); err != nil {
		t.Fatalf("Health() after Invalidate error = %v", err)
	}
	m.Close()
	waitClosed(2)
}

func TestBuildClientDefaultsAndTunnel(t *testing.T) {
	// 默认端口 8086，HTTP scheme，token 仅进内存字段。
	cfg := &conn.ConnConfig{ID: "default-port", Host: "influx.local", Password: "tok", Extra: map[string]string{"org": "team"}}
	c, err := buildClient(cfg, nil)
	if err != nil {
		t.Fatalf("buildClient(default) error = %v", err)
	}
	t.Cleanup(c.closeIdle)
	if c.baseURL != "http://influx.local:8086" {
		t.Errorf("baseURL = %q, want http://influx.local:8086", c.baseURL)
	}
	if c.token != "tok" {
		t.Errorf("token = %q, want tok", c.token)
	}

	// SSHHost 存在且注入了 tunnel 时使用 tunnel 返回的本地地址。
	var gotTarget string
	var gotCfg *conn.ConnConfig
	tunnelCfg := &conn.ConnConfig{ID: "tunnel", Host: "db.internal", Port: 2200, SSHHost: "bastion", Password: "tok"}
	c2, err := buildClient(tunnelCfg, func(c3 *conn.ConnConfig, target string) (string, error) {
		gotCfg = c3
		gotTarget = target
		return "127.0.0.1:43210", nil
	})
	if err != nil {
		t.Fatalf("buildClient(tunnel) error = %v", err)
	}
	t.Cleanup(c2.closeIdle)
	if gotCfg != tunnelCfg {
		t.Error("tunnel callback did not receive the conn config")
	}
	if gotTarget != "db.internal:2200" {
		t.Errorf("tunnel target = %q, want db.internal:2200", gotTarget)
	}
	if c2.baseURL != "http://127.0.0.1:43210" {
		t.Errorf("tunnel baseURL = %q, want http://127.0.0.1:43210", c2.baseURL)
	}

	_, err = buildClient(tunnelCfg, func(*conn.ConnConfig, string) (string, error) {
		return "", errors.New("connection refused")
	})
	if err == nil || err.Error() != "influxdb: ssh tunnel failed: connection refused" {
		t.Errorf("buildClient(tunnel error) = %v", err)
	}

	_, err = buildClient(tunnelCfg, func(*conn.ConnConfig, string) (string, error) {
		return "no-port-here", nil
	})
	if err == nil || !strings.Contains(err.Error(), "influxdb: invalid ssh tunnel address") {
		t.Errorf("buildClient(bad tunnel address) = %v", err)
	}
}

// TestResolveOrgByIDPrecedence 验证 org 解析先精确匹配 ID、再匹配名称：
// 即使第一页已出现精确名称，后续页出现 ID 相同的 org 时也必须返回 ID 对应的 org。
func TestResolveOrgByIDPrecedence(t *testing.T) {
	ctx := context.Background()
	page1 := make([]influxOrg, 0, 100)
	for i := 0; i < 100; i++ {
		page1 = append(page1, influxOrg{ID: fmt.Sprintf("fill-%03d", i), Name: fmt.Sprintf("org-%03d", i)})
	}
	page1[3] = influxOrg{ID: "name-id", Name: "Target"}
	page2 := []influxOrg{
		{ID: "other-id", Name: "target"},
		{ID: "Target", Name: "by-id"},
	}

	srv, log := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/orgs" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("offset") {
		case "0":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: page1})
		case "100":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: page2})
		default:
			t.Errorf("unexpected orgs offset %q", r.URL.Query().Get("offset"))
			fakeJSON(w, http.StatusOK, influxOrgsResponse{})
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "org-id-priority", "Target")
	c, err := buildClient(cfg, nil)
	if err != nil {
		t.Fatalf("buildClient: %v", err)
	}
	t.Cleanup(c.closeIdle)

	id, err := c.resolveOrg(ctx, "  Target \t")
	if err != nil {
		t.Fatalf("resolveOrg() error = %v", err)
	}
	if id != "Target" {
		t.Errorf("resolveOrg() = %q, want Target (exact org ID must win over a same-named org)", id)
	}
	calls := log.all()
	if len(calls) != 2 {
		t.Fatalf("orgs request count = %d, want 2 (must not stop at the exact-name candidate): %+v", len(calls), calls)
	}
	for i, wantOffset := range []string{"0", "100"} {
		if got := calls[i].Query.Get("offset"); got != wantOffset {
			t.Errorf("orgs call %d offset = %q, want %q", i, got, wantOffset)
		}
	}
}

// TestBuildClientSSHNormalizesTarget 验证 SSH 隧道目标统一补默认端口并用
// net.JoinHostPort 规范化 IPv6 地址，而不是直接使用 cfg.Address()。
func TestBuildClientSSHNormalizesTarget(t *testing.T) {
	cases := []struct {
		name       string
		host       string
		port       int
		wantTarget string
	}{
		{"default port", "db.internal", 0, "db.internal:8086"},
		{"IPv6 default port", "::1", 0, "[::1]:8086"},
		{"IPv6 bracketed host with port", "[2001:db8::1]", 2200, "[2001:db8::1]:2200"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotTarget string
			cfg := &conn.ConnConfig{ID: "ssh-target-" + tc.name, Host: tc.host, Port: tc.port, SSHHost: "bastion", Password: "tok"}
			c, err := buildClient(cfg, func(_ *conn.ConnConfig, target string) (string, error) {
				gotTarget = target
				return "127.0.0.1:43210", nil
			})
			if err != nil {
				t.Fatalf("buildClient() error = %v", err)
			}
			t.Cleanup(c.closeIdle)
			if gotTarget != tc.wantTarget {
				t.Errorf("tunnel target = %q, want %q", gotTarget, tc.wantTarget)
			}
			if c.baseURL != "http://127.0.0.1:43210" {
				t.Errorf("tunnel baseURL = %q, want http://127.0.0.1:43210", c.baseURL)
			}
		})
	}

	c, err := buildClient(&conn.ConnConfig{ID: "ipv6-direct", Host: "::1", Password: "tok"}, nil)
	if err != nil {
		t.Fatalf("buildClient(IPv6 direct) error = %v", err)
	}
	t.Cleanup(c.closeIdle)
	if c.baseURL != "http://[::1]:8086" {
		t.Errorf("IPv6 direct baseURL = %q, want http://[::1]:8086", c.baseURL)
	}
}

// TestBuildClientTokenNormalization 验证 Token 首尾空白会被去掉，而内部仍含
// 控制字符时返回明确的 ValidationError（避免 http.Header 报底层错误）。
func TestBuildClientTokenNormalization(t *testing.T) {
	c, err := buildClient(&conn.ConnConfig{ID: "token-padded", Host: "influx.local", Password: " \t padded-token \r\n"}, nil)
	if err != nil {
		t.Fatalf("buildClient(padded token) error = %v", err)
	}
	t.Cleanup(c.closeIdle)
	if c.token != "padded-token" {
		t.Errorf("token = %q, want padded-token", c.token)
	}

	for _, raw := range []string{"bad\nline", "bad\ttab", "bad\x00nul", "bad\x7fdel"} {
		_, err := buildClient(&conn.ConnConfig{Host: "influx.local", Password: raw}, nil)
		if err == nil || !strings.Contains(err.Error(), "influxdb: API token contains control characters") {
			t.Errorf("buildClient(token %q) error = %v, want control-character validation error", raw, err)
			continue
		}
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("buildClient(token %q) error type = %T, want *ValidationError", raw, err)
		}
	}
}

// TestResponseBodyLimit 验证上游响应体超过上限时立即返回可读错误，
// 恰好等于上限时仍能正常读取。
func TestResponseBodyLimit(t *testing.T) {
	ctx := context.Background()
	const limit = 100
	var size atomic.Int32
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", int(size.Load())))
	})
	cfg := mustConfig(t, srv, "response-limit", "team")
	c, err := buildClient(cfg, nil)
	if err != nil {
		t.Fatalf("buildClient: %v", err)
	}
	t.Cleanup(c.closeIdle)
	c.maxResponseBytes = limit

	size.Store(limit)
	resp, err := c.do(ctx, http.MethodGet, "/health", nil, nil, "", "application/json", 0)
	if err != nil {
		t.Fatalf("do(exact limit) error = %v", err)
	}
	if len(resp.body) != limit {
		t.Errorf("do(exact limit) body length = %d, want %d", len(resp.body), limit)
	}

	size.Store(limit + 1)
	_, err = c.do(ctx, http.MethodGet, "/health", nil, nil, "", "application/json", 0)
	if err == nil || !strings.Contains(err.Error(), "response body too large (limit 100 bytes)") {
		t.Errorf("do(over limit) error = %v, want response body too large", err)
	}
}

// TestQueryUpstreamErrorCarriesStatus 验证 manager 返回的错误是带原始状态码的
// *UpstreamError，供 API 层区分 400/403/404 与 5xx；Error() 文本保持不变。
func TestQueryUpstreamErrorCarriesStatus(t *testing.T) {
	srv, _ := startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/query":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"code":"forbidden","message":"insufficient permissions"}`)
		default:
			http.NotFound(w, r)
		}
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "upstream-status", "team")

	_, err := m.Query(context.Background(), cfg, `from(bucket: "telemetry")`)
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("Query() error = %T %v, want *UpstreamError", err, err)
	}
	if ue.Status != http.StatusForbidden {
		t.Errorf("UpstreamError.Status = %d, want 403", ue.Status)
	}
	if want := "influxdb: query failed: insufficient permissions"; err.Error() != want {
		t.Errorf("Query() error = %q, want %q", err.Error(), want)
	}
}
