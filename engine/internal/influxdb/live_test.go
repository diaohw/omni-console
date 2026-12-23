package influxdb

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"omni-console/engine/internal/conn"
)

// TestLiveInfluxDBSmoke 是可选的真实 InfluxDB 2.x 冒烟测试（默认跳过）。
//
//	INFLUX_LIVE_URL=http://127.0.0.1:18086 INFLUX_LIVE_TOKEN=... INFLUX_LIVE_ORG=omni-test \
//	  go test ./internal/influxdb -run TestLiveInfluxDBSmoke -v
//
// 它会创建一个唯一命名、临时保留的 bucket，写入一个点，查询并删除该点，最后删除 bucket；
// 因此不依赖预置 bucket，也不会在成功后留下数据。
func TestLiveInfluxDBSmoke(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("INFLUX_LIVE_URL"))
	if base == "" {
		t.Skip("INFLUX_LIVE_URL 未设置，跳过真实 InfluxDB 冒烟测试")
	}
	token := os.Getenv("INFLUX_LIVE_TOKEN")
	org := os.Getenv("INFLUX_LIVE_ORG")

	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("INFLUX_LIVE_URL 无法解析: %v", err)
	}
	host, portText, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("INFLUX_LIVE_URL 缺少 host:port: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("INFLUX_LIVE_URL 端口无效: %v", err)
	}

	cfg := &conn.ConnConfig{
		ID:       "influx-live-smoke",
		Name:     "influx-live-smoke",
		Type:     conn.TypeInfluxDB,
		Host:     host,
		Port:     port,
		Password: token,
		Extra:    map[string]string{"org": org},
	}
	m := NewManager(nil)
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := m.TestConnection(ctx, cfg); err != nil {
		t.Fatalf("TestConnection() error = %v", err)
	}
	h, err := m.Health(ctx, cfg)
	if err != nil {
		t.Fatalf("Health() error = %v", err)
	}
	t.Logf("health: name=%q status=%q version=%q commit=%q message=%q", h.Name, h.Status, h.Version, h.Commit, h.Message)

	ov, err := m.Overview(ctx, cfg)
	if err != nil {
		t.Fatalf("Overview() error = %v", err)
	}
	t.Logf("overview: %+v", *ov)
	if ov.Org != org {
		t.Errorf("Overview().Org = %q, want %q", ov.Org, org)
	}
	if ov.Status != h.Status || ov.Version != h.Version {
		t.Errorf("Overview() health fields = %q/%q, want %q/%q", ov.Status, ov.Version, h.Status, h.Version)
	}

	buckets, err := m.Buckets(ctx, cfg)
	if err != nil {
		t.Fatalf("Buckets() error = %v", err)
	}
	var manualUser, manualSystem, manualFinite int
	for _, b := range buckets {
		t.Logf("bucket: name=%q type=%q retentionSeconds=%d", b.Name, b.Type, b.RetentionSeconds)
		switch strings.ToLower(strings.TrimSpace(b.Type)) {
		case "user":
			manualUser++
			if b.RetentionSeconds > 0 {
				manualFinite++
			}
		case "system":
			manualSystem++
		}
	}
	if ov.BucketCount != len(buckets) || ov.UserBuckets != manualUser || ov.SystemBuckets != manualSystem || ov.FiniteRetention != manualFinite {
		t.Errorf("Overview() counts = %+v, manual = total %d user %d system %d finite %d", *ov, len(buckets), manualUser, manualSystem, manualFinite)
	}

	// 用唯一名称创建临时 bucket；成功后以 defer 清理。
	name := fmt.Sprintf("omni-backend-smoke-%d", time.Now().UnixNano())
	if err := m.CreateBucket(ctx, cfg, CreateBucketRequest{Name: name, RetentionSeconds: 3600, Description: "influx backend live smoke"}); err != nil {
		t.Fatalf("CreateBucket() error = %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		cleanupBuckets, listErr := m.Buckets(cleanupCtx, cfg)
		if listErr != nil {
			t.Logf("cleanup: list buckets: %v", listErr)
			return
		}
		for _, b := range cleanupBuckets {
			if b.Name != name {
				continue
			}
			req, reqErr := http.NewRequestWithContext(cleanupCtx, http.MethodDelete, strings.TrimRight(base, "/")+"/api/v2/buckets/"+url.PathEscape(b.ID), nil)
			if reqErr != nil {
				t.Logf("cleanup: new request: %v", reqErr)
				return
			}
			req.Header.Set("Authorization", "Token "+token)
			resp, doErr := http.DefaultClient.Do(req)
			if doErr != nil {
				t.Logf("cleanup: delete bucket %s: %v", b.ID, doErr)
				return
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
				t.Logf("cleanup: delete bucket %s status=%d body=%s", b.ID, resp.StatusCode, strings.TrimSpace(string(body)))
				return
			}
			t.Logf("cleanup: deleted bucket %q (%s)", name, b.ID)
			return
		}
		t.Logf("cleanup: bucket %q not found (nothing to delete)", name)
	}()

	createdBuckets, err := m.Buckets(ctx, cfg)
	if err != nil {
		t.Fatalf("Buckets() after create error = %v", err)
	}
	var created *BucketStat
	for i := range createdBuckets {
		if createdBuckets[i].Name == name {
			created = &createdBuckets[i]
			break
		}
	}
	if created == nil {
		t.Fatalf("created bucket %q not found in list", name)
	}
	if created.RetentionSeconds != 3600 {
		t.Errorf("created bucket retentionSeconds = %d, want 3600", created.RetentionSeconds)
	}
	if created.Type != "user" {
		t.Errorf("created bucket type = %q, want user", created.Type)
	}

	measurement := "backend_smoke"
	pointTime := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	line := fmt.Sprintf("%s,source=backend value=42i %d", measurement, pointTime.UnixNano())
	if err := m.Write(ctx, cfg, WriteRequest{Bucket: name, Data: line, Precision: "ns"}); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	// schema.measurements / fieldKeys / tagKeys 对刚写入的数据可能需要短暂等待。
	waitUntil := func(label string, check func() bool) bool {
		deadline := time.Now().Add(10 * time.Second)
		for {
			if check() {
				return true
			}
			if time.Now().After(deadline) {
				t.Logf("%s did not become visible within 10s", label)
				return false
			}
			time.Sleep(300 * time.Millisecond)
		}
	}

	var measurements []string
	if !waitUntil("measurements", func() bool {
		var listErr error
		measurements, listErr = m.Measurements(ctx, cfg, name)
		if listErr != nil {
			t.Fatalf("Measurements() error = %v", listErr)
		}
		for _, got := range measurements {
			if got == measurement {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("Measurements() = %v, measurement %q not visible", measurements, measurement)
	}
	t.Logf("measurements: %v", measurements)

	var schema *Schema
	if !waitUntil("schema", func() bool {
		var schemaErr error
		schema, schemaErr = m.Schema(ctx, cfg, name, measurement)
		if schemaErr != nil {
			t.Fatalf("Schema() error = %v", schemaErr)
		}
		hasValue, hasSource := false, false
		for _, f := range schema.Fields {
			if f == "value" {
				hasValue = true
			}
		}
		for _, tag := range schema.Tags {
			if tag == "source" {
				hasSource = true
			}
		}
		return hasValue && hasSource
	}) {
		t.Fatalf("Schema() = %+v, want fields contain value and tags contain source", schema)
	}
	t.Logf("schema: %+v", *schema)

	flux := fmt.Sprintf("from(bucket: %q) |> range(start: -5m) |> filter(fn: (r) => r._measurement == %q)", name, measurement)
	res, err := m.Query(ctx, cfg, flux)
	if err != nil {
		t.Fatalf("Query() error = %v", err)
	}
	t.Logf("query: columns=%v rowCount=%d durationMs=%d rows=%v", res.Columns, res.RowCount, res.DurationMs, res.Rows)
	if res.RowCount < 1 {
		t.Fatalf("Query() rowCount = %d, want at least 1", res.RowCount)
	}
	if len(res.Rows) != res.RowCount {
		t.Errorf("Query() len(rows)=%d, rowCount=%d", len(res.Rows), res.RowCount)
	}

	// 删除刚写入的点，并等待它从查询结果中消失。
	deleteStart := pointTime.Add(-time.Second).Format(time.RFC3339Nano)
	deleteStop := pointTime.Add(time.Second).Format(time.RFC3339Nano)
	predicate := fmt.Sprintf("_measurement=%q", measurement)
	if err := m.Delete(ctx, cfg, DeleteRequest{Bucket: name, Start: deleteStart, Stop: deleteStop, Predicate: predicate}); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	remaining := -1
	if !waitUntil("delete visibility", func() bool {
		after, queryErr := m.Query(ctx, cfg, flux)
		if queryErr != nil {
			t.Fatalf("Query() after delete error = %v", queryErr)
		}
		remaining = after.RowCount
		return after.RowCount == 0
	}) {
		t.Fatalf("points still present after Delete: rowCount=%d", remaining)
	}
	t.Logf("delete: point removed from query result")

	// 无效 Flux 必须返回包含真实原因的 influxdb: query failed 错误。
	_, invalidErr := m.Query(ctx, cfg, `from(bucket: "no-such-bucket") |> thisIsNotAFluxFunction()`)
	if invalidErr == nil {
		t.Errorf("Query(invalid flux) = nil error, want query failed")
	} else {
		t.Logf("invalid query error: %v", invalidErr)
		if !strings.HasPrefix(invalidErr.Error(), "influxdb: query failed:") {
			t.Errorf("invalid query error = %q, want influxdb: query failed: ... prefix", invalidErr)
		}
	}
}
