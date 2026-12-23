package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"omni-console/engine/internal/conn"
	influxx "omni-console/engine/internal/influxdb"
	"omni-console/engine/internal/store"
)

// TestInfluxDBHandlerIntegration 用真实 conn.Service + httptest 假 Influx 服务验证
// 路由注册、404/400/500 映射、空数组不是 null，以及每种操作的端到端 JSON 形状。
func TestInfluxDBHandlerIntegration(t *testing.T) {
	const token = "influx-api-test-token"
	const org = "team"

	var requestedAuth []string
	var queryBodies []string
	var bucketBodies []string
	var writeQueries []url.Values
	var deleteBodies []string

	writeCSVValues := func(w http.ResponseWriter, values ...string) {
		var b strings.Builder
		b.WriteString("#datatype,string,long,string\n#group,false,false,false\n#default,_result,,\n,result,table,_value\n")
		for _, v := range values {
			b.WriteString(",,0," + v + "\n")
		}
		_, _ = io.WriteString(w, b.String())
	}

	const genericQueryCSV = "#datatype,string,long,dateTime:RFC3339,double\n#group,false,false,false,false\n#default,_result,,,\n,result,table,_time,_value\n,,0,2026-01-01T00:00:00Z,1.5\n"

	influxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedAuth = append(requestedAuth, r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"name":"influxdb","message":"","status":"pass","checks":[],"version":"2.7.11","commit":"deadbeef"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/orgs":
			_, _ = io.WriteString(w, `{"orgs":[{"id":"org-1","name":"team"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/buckets":
			_, _ = io.WriteString(w, `{"buckets":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/buckets":
			body, _ := io.ReadAll(r.Body)
			bucketBodies = append(bucketBodies, string(body))
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"b-new","orgID":"org-1","name":"new","type":"user","retentionRules":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/query":
			var payload struct {
				Query string `json:"query"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			queryBodies = append(queryBodies, payload.Query)
			switch {
			case strings.Contains(payload.Query, "schema.measurements"):
				writeCSVValues(w, "cpu", "mem")
			case strings.Contains(payload.Query, "schema.measurementFieldKeys"):
				writeCSVValues(w, "usage")
			case strings.Contains(payload.Query, "schema.measurementTagKeys"):
				writeCSVValues(w, "host")
			default:
				_, _ = io.WriteString(w, genericQueryCSV)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/write":
			writeQueries = append(writeQueries, r.URL.Query())
			_, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/delete":
			body, _ := io.ReadAll(r.Body)
			deleteBodies = append(deleteBodies, string(body))
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(influxSrv.Close)

	u, err := url.Parse(influxSrv.URL)
	if err != nil {
		t.Fatalf("parse fake influx URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("split fake influx host/port: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse fake influx port: %v", err)
	}

	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "api-influx-test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := conn.NewService(st, nil, conn.DeriveMasterKey("api-influx-test-master-key"))

	cfg := &conn.ConnConfig{
		Name:     "influx-api",
		Type:     conn.TypeInfluxDB,
		Host:     host,
		Port:     port,
		Password: token,
		Extra:    map[string]string{"org": org},
	}
	if err := svc.Save(cfg); err != nil {
		t.Fatalf("save influx connection: %v", err)
	}
	if cfg.ID == "" {
		t.Fatal("saved influx connection has empty ID")
	}
	if cfg.Category != conn.CategoryTimeseries {
		t.Errorf("saved category = %q, want %q", cfg.Category, conn.CategoryTimeseries)
	}
	got, err := svc.Get(cfg.ID)
	if err != nil {
		t.Fatalf("get saved influx connection: %v", err)
	}
	if got.Password != token {
		t.Errorf("stored password did not round-trip")
	}
	if got.Extra["org"] != org {
		t.Errorf("stored org = %q, want %q", got.Extra["org"], org)
	}

	mgr := influxx.NewManager(nil)
	t.Cleanup(mgr.Close)
	mux := http.NewServeMux()
	NewInfluxDBHandler(mgr, svc).Register(mux)

	base := "/api/influxdb/" + cfg.ID
	do := func(method, path string, body any) (*httptest.ResponseRecorder, string) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal request body: %v", err)
			}
			reader = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, base+path, reader)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr, rr.Body.String()
	}
	decodeObject := func(t *testing.T, body string) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			t.Fatalf("decode response object %q: %v", body, err)
		}
		return m
	}

	t.Run("health", func(t *testing.T) {
		rr, body := do(http.MethodGet, "/health", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("health status = %d body=%s", rr.Code, body)
		}
		m := decodeObject(t, body)
		if m["name"] != "influxdb" || m["version"] != "2.7.11" || m["commit"] != "deadbeef" || m["status"] != "pass" {
			t.Errorf("health response = %s", body)
		}
		checks, ok := m["checks"].([]any)
		if !ok || checks == nil {
			t.Errorf("health checks = %#v, want [] (not null)", m["checks"])
		}
	})

	t.Run("overview", func(t *testing.T) {
		rr, body := do(http.MethodGet, "/overview", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("overview status = %d body=%s", rr.Code, body)
		}
		m := decodeObject(t, body)
		if m["org"] != org || m["status"] != "pass" || m["version"] != "2.7.11" {
			t.Errorf("overview response = %s", body)
		}
		for _, key := range []string{"bucketCount", "userBuckets", "systemBuckets", "finiteRetention"} {
			if v, ok := m[key]; !ok || v != float64(0) {
				t.Errorf("overview[%q] = %#v (exists=%v), want 0", key, v, ok)
			}
		}
	})

	t.Run("buckets empty array", func(t *testing.T) {
		rr, body := do(http.MethodGet, "/buckets", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("buckets status = %d body=%s", rr.Code, body)
		}
		if strings.TrimSpace(body) != "[]" {
			t.Errorf("empty buckets body = %q, want [] (not null)", strings.TrimSpace(body))
		}
	})

	t.Run("create bucket", func(t *testing.T) {
		rr, body := do(http.MethodPost, "/buckets", map[string]any{"name": "new", "retentionSeconds": 3600, "description": "d"})
		if rr.Code != http.StatusOK {
			t.Fatalf("create bucket status = %d body=%s", rr.Code, body)
		}
		m := decodeObject(t, body)
		if ok, _ := m["ok"].(bool); !ok {
			t.Errorf("create bucket response = %s, want {ok:true}", body)
		}
		if len(bucketBodies) != 1 || !strings.Contains(bucketBodies[0], `"orgID":"org-1"`) {
			t.Errorf("create bucket bodies = %v, want orgID org-1", bucketBodies)
		}
	})

	t.Run("validation errors map to 400", func(t *testing.T) {
		cases := []struct {
			name string
			path string
			body any
			want string
		}{
			{"create bucket blank name", "/buckets", map[string]any{"name": "  ", "retentionSeconds": 0}, "bucket name is required"},
			{"measurements missing bucket", "/measurements", nil, "bucket is required"},
			{"schema missing measurement", "/schema?bucket=telemetry", nil, "measurement is required"},
			{"query blank", "/query", map[string]any{"query": "   "}, "query is required"},
			{"write invalid precision", "/write", map[string]any{"bucket": "telemetry", "data": "m v=1", "precision": "m"}, "invalid precision"},
			{"delete missing stop", "/delete", map[string]any{"bucket": "telemetry", "start": "2026-01-01T00:00:00Z"}, "stop is required"},
		}
		for _, tc := range cases {
			method := http.MethodGet
			if tc.body != nil {
				method = http.MethodPost
			}
			rr, body := do(method, tc.path, tc.body)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("%s status = %d body=%s, want 400", tc.name, rr.Code, body)
				continue
			}
			m := decodeObject(t, body)
			msg, _ := m["error"].(string)
			if !strings.Contains(msg, "influxdb:") || !strings.Contains(msg, tc.want) {
				t.Errorf("%s error = %q, want contains %q with influxdb prefix", tc.name, msg, tc.want)
			}
		}
	})

	t.Run("measurements", func(t *testing.T) {
		rr, body := do(http.MethodGet, "/measurements?bucket=telemetry", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("measurements status = %d body=%s", rr.Code, body)
		}
		var values []string
		if err := json.Unmarshal([]byte(body), &values); err != nil {
			t.Fatalf("decode measurements: %v", err)
		}
		if len(values) != 2 || values[0] != "cpu" || values[1] != "mem" {
			t.Errorf("measurements = %v, want [cpu mem]", values)
		}
	})

	t.Run("schema", func(t *testing.T) {
		rr, body := do(http.MethodGet, "/schema?bucket=telemetry&measurement=cpu", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("schema status = %d body=%s", rr.Code, body)
		}
		var schema struct {
			Measurement string   `json:"measurement"`
			Fields      []string `json:"fields"`
			Tags        []string `json:"tags"`
		}
		if err := json.Unmarshal([]byte(body), &schema); err != nil {
			t.Fatalf("decode schema: %v", err)
		}
		if schema.Measurement != "cpu" || len(schema.Fields) != 1 || schema.Fields[0] != "usage" || len(schema.Tags) != 1 || schema.Tags[0] != "host" {
			t.Errorf("schema = %+v body=%s", schema, body)
		}
	})

	t.Run("query", func(t *testing.T) {
		flux := `from(bucket: "telemetry") |> range(start: -1h)`
		rr, body := do(http.MethodPost, "/query", map[string]any{"query": flux})
		if rr.Code != http.StatusOK {
			t.Fatalf("query status = %d body=%s", rr.Code, body)
		}
		var result struct {
			Columns    []string         `json:"columns"`
			Rows       []map[string]any `json:"rows"`
			RowCount   int              `json:"rowCount"`
			DurationMs int64            `json:"durationMs"`
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatalf("decode query result: %v", err)
		}
		if len(result.Columns) != 2 || result.Columns[0] != "_time" || result.Columns[1] != "_value" {
			t.Errorf("query columns = %v, want [_time _value]", result.Columns)
		}
		if result.RowCount != 1 || len(result.Rows) != 1 || result.Rows[0]["_value"] != 1.5 {
			t.Errorf("query rows = %+v (count=%d) body=%s", result.Rows, result.RowCount, body)
		}
		if result.DurationMs < 0 {
			t.Errorf("query durationMs = %d, want >= 0", result.DurationMs)
		}
		found := false
		for _, q := range queryBodies {
			if q == flux {
				found = true
			}
		}
		if !found {
			t.Errorf("fake influx did not receive the exact query; got %v", queryBodies)
		}
	})

	t.Run("write", func(t *testing.T) {
		rr, body := do(http.MethodPost, "/write", map[string]any{"bucket": "telemetry", "data": "m v=1"})
		if rr.Code != http.StatusOK {
			t.Fatalf("write status = %d body=%s", rr.Code, body)
		}
		m := decodeObject(t, body)
		if ok, _ := m["ok"].(bool); !ok {
			t.Errorf("write response = %s, want {ok:true}", body)
		}
		if len(writeQueries) != 1 || writeQueries[0].Get("precision") != "ns" || writeQueries[0].Get("org") != "org-1" || writeQueries[0].Get("bucket") != "telemetry" {
			t.Errorf("write queries = %v", writeQueries)
		}
	})

	t.Run("delete", func(t *testing.T) {
		rr, body := do(http.MethodPost, "/delete", map[string]any{
			"bucket": "telemetry", "start": "2026-01-01T00:00:00Z", "stop": "2026-01-02T00:00:00Z",
		})
		if rr.Code != http.StatusOK {
			t.Fatalf("delete status = %d body=%s", rr.Code, body)
		}
		m := decodeObject(t, body)
		if ok, _ := m["ok"].(bool); !ok {
			t.Errorf("delete response = %s, want {ok:true}", body)
		}
		if len(deleteBodies) != 1 || !strings.Contains(deleteBodies[0], `"start":"2026-01-01T00:00:00Z"`) {
			t.Errorf("delete bodies = %v", deleteBodies)
		}
	})

	t.Run("invalid JSON maps to 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, base+"/query", strings.NewReader("{"))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("invalid JSON status = %d body=%s, want 400", rr.Code, rr.Body.String())
		}
		m := decodeObject(t, rr.Body.String())
		if msg, _ := m["error"].(string); !strings.Contains(msg, "invalid request body") {
			t.Errorf("invalid JSON error = %q, want invalid request body", msg)
		}
	})

	t.Run("oversized request bodies map to 413", func(t *testing.T) {
		payload := `{"query":"` + strings.Repeat("a", maxInfluxRequestBodyBytes) + `"}`
		for _, path := range []string{"/buckets", "/query", "/write", "/delete"} {
			req := httptest.NewRequest(http.MethodPost, base+path, strings.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)
			if rr.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("%s status = %d body=%s, want 413", path, rr.Code, rr.Body.String())
				continue
			}
			m := decodeObject(t, rr.Body.String())
			if msg, _ := m["error"].(string); !strings.Contains(msg, "request body too large") {
				t.Errorf("%s error = %q, want request body too large", path, msg)
			}
		}
	})

	t.Run("unknown connection maps to 404", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/influxdb/does-not-exist/health", nil)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("unknown connection status = %d body=%s, want 404", rr.Code, rr.Body.String())
		}
		m := decodeObject(t, rr.Body.String())
		if msg, _ := m["error"].(string); msg == "" {
			t.Errorf("unknown connection error = %q, want non-empty error", msg)
		}
	})

	for i, gotAuth := range requestedAuth {
		if gotAuth != "Token "+token {
			t.Errorf("influx request #%d Authorization = %q, want Token <token>", i, gotAuth)
		}
	}
	if len(requestedAuth) == 0 {
		t.Error("fake influx server received no requests")
	}
}

// TestWriteInfluxErrorStatusMapping 验证上游状态码到 Omni HTTP 状态的映射：
// 400/403/404 原样；401 不得原样透传（避免前端误判登录失效）；5xx 统一 502。
func TestWriteInfluxErrorStatusMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"validation", &influxx.ValidationError{Msg: "influxdb: query is required"}, http.StatusBadRequest},
		{"upstream 400", &influxx.UpstreamError{Status: http.StatusBadRequest, Message: "influxdb: query failed: bad query"}, http.StatusBadRequest},
		{"upstream 401 must not look like Omni auth failure", &influxx.UpstreamError{Status: http.StatusUnauthorized, Message: "influxdb: query failed: unauthorized"}, http.StatusBadGateway},
		{"upstream 403", &influxx.UpstreamError{Status: http.StatusForbidden, Message: "influxdb: query failed: forbidden"}, http.StatusForbidden},
		{"upstream 404", &influxx.UpstreamError{Status: http.StatusNotFound, Message: "influxdb: query failed: not found"}, http.StatusNotFound},
		{"upstream 500", &influxx.UpstreamError{Status: http.StatusInternalServerError, Message: "influxdb: query failed: boom"}, http.StatusBadGateway},
		{"upstream 503", &influxx.UpstreamError{Status: http.StatusServiceUnavailable, Message: "influxdb: query failed: busy"}, http.StatusBadGateway},
		{"internal error", errors.New("influxdb: unexpected"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			writeInfluxError(rr, tc.err)
			if rr.Code != tc.want {
				t.Errorf("status = %d, want %d (body=%s)", rr.Code, tc.want, rr.Body.String())
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode error body: %v (%s)", err, rr.Body.String())
			}
			if body.Error != tc.err.Error() {
				t.Errorf("error = %q, want unchanged message %q", body.Error, tc.err.Error())
			}
		})
	}
}
