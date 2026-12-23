package influxdb

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// newQueryServer 启动一个处理 GET /api/v2/orgs 与 POST /api/v2/query 的假 Influx 服务。
func newQueryServer(t *testing.T, queryHandler http.HandlerFunc) (*httptest.Server, *requestLog) {
	t.Helper()
	return startRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/orgs":
			fakeJSON(w, http.StatusOK, influxOrgsResponse{Orgs: []influxOrg{{ID: "org-1", Name: "team"}}})
		case "/api/v2/query":
			queryHandler(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

// writeAnnotatedTable 用 csv.Writer 写出一张标准 annotated CSV 表：注解行 + 表头 + 数据行。
// header 含前导空占位列，datatypes/groups/defaults 与 header[1:] 一一对应。
func writeAnnotatedTable(b *strings.Builder, header, datatypes, groups, defaults []string, rows [][]string) {
	w := csv.NewWriter(b)
	_ = w.Write(append([]string{"#datatype"}, datatypes...))
	_ = w.Write(append([]string{"#group"}, groups...))
	_ = w.Write(append([]string{"#default"}, defaults...))
	_ = w.Write(header)
	for _, row := range rows {
		_ = w.Write(row)
	}
	w.Flush()
}

func TestParseAnnotatedCSVMultiTable(t *testing.T) {
	header1 := []string{"", "result", "table", "_time", "_value", "_field", "tag"}
	datatypes1 := []string{"string", "long", "dateTime:RFC3339", "double", "string", "string"}
	groups1 := []string{"false", "false", "false", "false", "true", "true"}
	defaults1 := []string{"_result", "", "", "", "", ""}
	rows1 := [][]string{
		{"", "", "0", "2026-01-02T03:04:05Z", "1.5", "temp", "host-a"},
		{"", "", "0", "2026-01-02T03:05:05Z", "2.5", "temp", "host-a"},
		{"", "", "0", "2026-01-02T03:06:05Z", "", "temp", ""},
	}

	header2 := []string{"", "result", "table", "_time", "_value", "active", "count", "ratio", "note"}
	datatypes2 := []string{"string", "long", "dateTime:RFC3339", "string", "boolean", "unsignedLong", "double", "string"}
	groups2 := []string{"false", "false", "false", "true", "false", "false", "false", "false"}
	defaults2 := []string{"_result", "", "", "", "", "", "", ""}
	rows2 := [][]string{
		{"", "", "1", "2026-02-03T04:05:06Z", "hello", "true", "42", "3.25", "quoted, \"value\"\nsecond line"},
		{"", "", "1", "2026-02-03T04:05:07Z", "world", "", "", "1.5", ""},
	}

	var b strings.Builder
	// BOM、警告注释和空行都应被忽略。
	b.WriteString("\ufeff#warning,some warning\n\n")
	writeAnnotatedTable(&b, header1, datatypes1, groups1, defaults1, rows1)
	b.WriteString("\n")
	writeAnnotatedTable(&b, header2, datatypes2, groups2, defaults2, rows2)

	columns, rows, err := parseAnnotatedCSV([]byte(b.String()))
	if err != nil {
		t.Fatalf("parseAnnotatedCSV() error = %v", err)
	}
	wantColumns := []string{"_time", "_value", "_field", "tag", "active", "count", "ratio", "note"}
	if !reflect.DeepEqual(columns, wantColumns) {
		t.Fatalf("columns = %v, want %v (union in first-seen order, result/table filtered)", columns, wantColumns)
	}
	if len(rows) != 5 {
		t.Fatalf("rows = %d, want 5", len(rows))
	}
	for i, row := range rows {
		if len(row) != len(wantColumns) {
			t.Errorf("row %d has %d keys, want %d (missing columns should be explicitly nil)", i, len(row), len(wantColumns))
		}
	}
	if _, exists := rows[0]["_measurement"]; exists {
		t.Error("a column that only exists in another table must not appear on unrelated rows")
	}
	if v, exists := rows[0]["active"]; !exists || v != nil {
		t.Errorf("rows[0][active] = %#v (exists=%v), want explicit nil", v, exists)
	}
	if v := rows[0]["_value"]; v != 1.5 {
		t.Errorf("rows[0][_value] = %#v (%T), want float64(1.5)", v, v)
	}
	if v := rows[1]["_value"]; v != 2.5 {
		t.Errorf("rows[1][_value] = %#v (%T), want float64(2.5)", v, v)
	}
	if v, exists := rows[2]["_value"]; !exists || v != nil {
		t.Errorf("rows[2][_value] = %#v (exists=%v), want explicit nil for empty double", v, exists)
	}
	if v := rows[2]["tag"]; v != nil {
		t.Errorf("rows[2][tag] = %#v, want nil for empty string", v)
	}
	if v := rows[3]["_time"]; v != "2026-02-03T04:05:06Z" {
		t.Errorf("rows[3][_time] = %#v, want dateTime kept as string", v)
	}
	if v := rows[3]["_value"]; v != "hello" {
		t.Errorf("rows[3][_value] = %#v, want string hello (table 2 datatype is string)", v)
	}
	if v := rows[3]["active"]; v != true {
		t.Errorf("rows[3][active] = %#v (%T), want bool true", v, v)
	}
	if v, ok := rows[3]["count"].(string); !ok || v != "42" {
		t.Errorf("rows[3][count] = %#v (%T), want string(42)", rows[3]["count"], rows[3]["count"])
	}
	if v := rows[3]["ratio"]; v != 3.25 {
		t.Errorf("rows[3][ratio] = %#v (%T), want float64(3.25)", v, v)
	}
	wantNote := "quoted, \"value\"\nsecond line"
	if v := rows[3]["note"]; v != wantNote {
		t.Errorf("rows[3][note] = %q, want %q (quoted comma/quote and embedded newline)", v, wantNote)
	}
	if v := rows[3]["tag"]; v != nil {
		t.Errorf("rows[3][tag] = %#v, want nil (missing column)", v)
	}
	if v := rows[4]["active"]; v != nil {
		t.Errorf("rows[4][active] = %#v, want nil for empty boolean", v)
	}
	if v := rows[4]["count"]; v != nil {
		t.Errorf("rows[4][count] = %#v, want nil for empty unsignedLong", v)
	}
	if v := rows[4]["ratio"]; v != 1.5 {
		t.Errorf("rows[4][ratio] = %#v, want float64(1.5)", v)
	}
	if v := rows[4]["note"]; v != nil {
		t.Errorf("rows[4][note] = %#v, want nil for empty string", v)
	}
}

// TestParseAnnotatedCSVErrorLikeColumnIsData 验证只有 error + reference 两列同时存在
// 才被当作 Flux 错误表；普通表中名为 error 的数据列必须正常返回。
func TestParseAnnotatedCSVErrorLikeColumnIsData(t *testing.T) {
	header := []string{"", "error", "_value"}
	datatypes := []string{"string", "string"}
	groups := []string{"false", "false"}
	defaults := []string{"", ""}
	rowsIn := [][]string{{"", "not a real failure", "7"}}
	var b strings.Builder
	writeAnnotatedTable(&b, header, datatypes, groups, defaults, rowsIn)

	columns, rows, err := parseAnnotatedCSV([]byte(b.String()))
	if err != nil {
		t.Fatalf("parseAnnotatedCSV() error = %v; a column named error alone must not fail the query", err)
	}
	wantColumns := []string{"error", "_value"}
	if !reflect.DeepEqual(columns, wantColumns) {
		t.Errorf("columns = %v, want %v", columns, wantColumns)
	}
	if len(rows) != 1 || rows[0]["error"] != "not a real failure" || rows[0]["_value"] != "7" {
		t.Errorf("rows = %#v, want one data row with error and _value columns", rows)
	}
}

// TestParseAnnotatedCSVHashPrefixedData 验证只忽略已知的 # 注解头，
// 普通数据字段以 "#" 开头时不会被当成注释/注解行吞掉。
func TestParseAnnotatedCSVHashPrefixedData(t *testing.T) {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"#datatype", "string"})
	_ = w.Write([]string{"#group", "false"})
	_ = w.Write([]string{"#default", ""})
	_ = w.Write([]string{"#warning", "still ignored"})
	_ = w.Write([]string{"_value"})
	_ = w.Write([]string{"#hashtag"})
	_ = w.Write([]string{"plain"})
	w.Flush()

	columns, rows, err := parseAnnotatedCSV([]byte(b.String()))
	if err != nil {
		t.Fatalf("parseAnnotatedCSV() error = %v", err)
	}
	if !reflect.DeepEqual(columns, []string{"_value"}) {
		t.Errorf("columns = %v, want [_value]", columns)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (#warning still ignored, #hashtag kept as data)", len(rows))
	}
	if rows[0]["_value"] != "#hashtag" || rows[1]["_value"] != "plain" {
		t.Errorf("rows = %#v, want #hashtag and plain", rows)
	}
}

// TestParseAnnotatedCSVRowLimit 验证结果行数达到上限后返回明确错误，避免超大查询耗尽内存。
func TestParseAnnotatedCSVRowLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString("#datatype,string,long,string\n#group,false,false,true\n#default,,,\n,result,table,_value\n")
	b.WriteString(strings.Repeat(",,0,x\n", influxMaxQueryRows+1))

	_, _, err := parseAnnotatedCSV([]byte(b.String()))
	if err == nil || !strings.Contains(err.Error(), "too many rows (limit 100000)") {
		t.Errorf("parseAnnotatedCSV() error = %v, want too many rows (limit 100000)", err)
	}
}

func TestParseAnnotatedCSVDefaults(t *testing.T) {
	header := []string{"", "result", "table", "val"}
	datatypes := []string{"string", "long", "string"}
	groups := []string{"false", "false", "false"}
	defaults := []string{"_result", "", "missing"}
	rowsIn := [][]string{
		{"", "", "0", ""},
		{"", "", "0", "explicit"},
	}
	var b strings.Builder
	writeAnnotatedTable(&b, header, datatypes, groups, defaults, rowsIn)

	columns, rows, err := parseAnnotatedCSV([]byte(b.String()))
	if err != nil {
		t.Fatalf("parseAnnotatedCSV() error = %v", err)
	}
	if !reflect.DeepEqual(columns, []string{"val"}) {
		t.Errorf("columns = %v, want [val] (result/table filtered)", columns)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if v := rows[0]["val"]; v != "missing" {
		t.Errorf("rows[0][val] = %#v, want default value \"missing\"", v)
	}
	if v := rows[1]["val"]; v != "explicit" {
		t.Errorf("rows[1][val] = %#v, want explicit", v)
	}
}

func TestParseAnnotatedCSVDuplicateHeaderIgnored(t *testing.T) {
	header := []string{"", "result", "table", "_value"}
	datatypes := []string{"string", "long", "string"}
	groups := []string{"false", "false", "false"}
	defaults := []string{"_result", "", ""}
	var b strings.Builder
	writeAnnotatedTable(&b, header, datatypes, groups, defaults, [][]string{{"", "", "0", "a"}})

	// 同一表头再次出现时不得新增重复列，也不得吞掉后续数据行。
	w := csv.NewWriter(&b)
	_ = w.Write(header)
	_ = w.Write([]string{"", "", "0", "b"})
	w.Flush()

	columns, rows, err := parseAnnotatedCSV([]byte(b.String()))
	if err != nil {
		t.Fatalf("parseAnnotatedCSV() error = %v", err)
	}
	if !reflect.DeepEqual(columns, []string{"_value"}) {
		t.Errorf("columns = %v, want [_value] (no duplicate columns)", columns)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0]["_value"] != "a" || rows[1]["_value"] != "b" {
		t.Errorf("rows values = %#v, %#v; want a, b", rows[0]["_value"], rows[1]["_value"])
	}
}

func TestParseAnnotatedCSVErrorTable(t *testing.T) {
	header := []string{"", "error", "reference"}
	datatypes := []string{"string", "string"}
	groups := []string{"true", "true"}
	defaults := []string{"", ""}
	rowsIn := [][]string{
		{"", "schema collision: cannot group boolean and float types together", ""},
	}
	var b strings.Builder
	writeAnnotatedTable(&b, header, datatypes, groups, defaults, rowsIn)

	_, _, err := parseAnnotatedCSV([]byte(b.String()))
	want := "schema collision: cannot group boolean and float types together"
	if err == nil || err.Error() != want {
		t.Fatalf("parseAnnotatedCSV(error table) error = %v, want %q", err, want)
	}
}

func TestParseAnnotatedCSVErrorAnnotation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"with message", "#error,boom from flux\n", "boom from flux"},
		{"without message", "#error\n", "influxdb returned an error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parseAnnotatedCSV([]byte(tc.body))
			if err == nil || err.Error() != tc.want {
				t.Errorf("parseAnnotatedCSV(%q) error = %v, want %q", tc.body, err, tc.want)
			}
		})
	}
}

func TestParseAnnotatedCSVEmpty(t *testing.T) {
	columns, rows, err := parseAnnotatedCSV(nil)
	if err != nil {
		t.Fatalf("parseAnnotatedCSV(nil) error = %v", err)
	}
	if columns == nil || rows == nil {
		t.Errorf("parseAnnotatedCSV(nil) = %#v, %#v; want non-nil empty slices", columns, rows)
	}
	if len(columns) != 0 || len(rows) != 0 {
		t.Errorf("parseAnnotatedCSV(nil) lengths = %d, %d; want 0, 0", len(columns), len(rows))
	}
}

func TestConvertCSVValue(t *testing.T) {
	tests := []struct {
		raw      string
		datatype string
		want     any
	}{
		{"42", "long", "42"},
		{"-7", "integer", "-7"},
		{"9223372036854775807", "int64", "9223372036854775807"},
		{"18446744073709551615", "unsignedLong", "18446744073709551615"},
		{"1.5", "double", float64(1.5)},
		{"-2.25", "float64", float64(-2.25)},
		{"true", "boolean", true},
		{"false", "bool", false},
		{"2026-01-01T00:00:00Z", "dateTime:RFC3339", "2026-01-01T00:00:00Z"},
		{"2026-01-01T00:00:00Z", "dateTime:RFC3339Nano", "2026-01-01T00:00:00Z"},
		{"hello", "string", "hello"},
		{"", "double", nil},
		{"", "string", nil},
		{"not-a-number", "long", "not-a-number"},
		{"NaN", "double", "NaN"},
		{"+Inf", "double", "+Inf"},
	}
	for _, tc := range tests {
		got := convertCSVValue(tc.raw, tc.datatype)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("convertCSVValue(%q, %q) = %#v (%T), want %#v (%T)", tc.raw, tc.datatype, got, got, tc.want, tc.want)
		}
	}
}

func TestQueryRequestAndResponse(t *testing.T) {
	ctx := context.Background()
	const flux = `from(bucket: "telemetry") |> range(start: -1h) |> limit(n: 2)`

	header := []string{"", "result", "table", "_time", "_value", "_field", "_measurement"}
	datatypes := []string{"string", "long", "dateTime:RFC3339", "double", "string", "string"}
	groups := []string{"false", "false", "false", "true", "false", "false"}
	defaults := []string{"_result", "", "", "", "", ""}
	rowsIn := [][]string{
		{"", "", "0", "2026-01-01T00:00:00Z", "1.5", "temp", "cpu"},
		{"", "", "0", "2026-01-01T00:01:00Z", "2.5", "temp", "cpu"},
	}
	var b strings.Builder
	writeAnnotatedTable(&b, header, datatypes, groups, defaults, rowsIn)
	csvBody := b.String()

	srv, log := newQueryServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, csvBody)
	})
	m := NewManager(nil)
	t.Cleanup(m.Close)
	cfg := mustConfig(t, srv, "query-ok", "team")
	res, err := m.Query(ctx, cfg, flux)
	if err != nil {
		t.Fatalf("Query() error = %v", err)
	}
	if res == nil {
		t.Fatal("Query() = nil")
	}
	wantColumns := []string{"_time", "_value", "_field", "_measurement"}
	if !reflect.DeepEqual(res.Columns, wantColumns) {
		t.Errorf("Query().Columns = %v, want %v", res.Columns, wantColumns)
	}
	if res.RowCount != 2 || len(res.Rows) != 2 {
		t.Errorf("Query().RowCount = %d, len(Rows) = %d; want 2, 2", res.RowCount, len(res.Rows))
	}
	if res.DurationMs < 0 {
		t.Errorf("Query().DurationMs = %d, want >= 0", res.DurationMs)
	}
	if v := res.Rows[0]["_value"]; v != 1.5 {
		t.Errorf("Rows[0][_value] = %#v (%T), want float64(1.5)", v, v)
	}
	if v := res.Rows[1]["_time"]; v != "2026-01-01T00:01:00Z" {
		t.Errorf("Rows[1][_time] = %#v, want dateTime string", v)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal QueryResult: %v", err)
	}
	var encodedMap map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &encodedMap); err != nil {
		t.Fatalf("unmarshal QueryResult JSON: %v", err)
	}
	for _, key := range []string{"columns", "rows", "rowCount", "durationMs"} {
		if _, ok := encodedMap[key]; !ok {
			t.Errorf("QueryResult JSON missing key %q: %s", key, encoded)
		}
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
		t.Errorf("query ?org = %q, want org-1 (resolved org ID)", got)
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
	if req.Query != flux {
		t.Errorf("query body query = %q, want %q", req.Query, flux)
	}
}

func TestQueryErrors(t *testing.T) {
	ctx := context.Background()
	const errorTable = "#datatype,string,string\n#group,true,true\n#default,,\n,error,reference\n,\"schema collision: cannot group boolean and float types together\",\n"
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{
			name:   "HTTP JSON error",
			status: http.StatusBadRequest,
			body:   `{"code":"invalid","message":"compilation failed: boom"}`,
			want:   "influxdb: query failed: compilation failed: boom",
		},
		{
			name:   "HTTP plain text error",
			status: http.StatusInternalServerError,
			body:   "upstream exploded",
			want:   "influxdb: query failed: upstream exploded",
		},
		{
			name:   "annotated CSV error table",
			status: http.StatusOK,
			body:   errorTable,
			want:   "influxdb: query failed: schema collision: cannot group boolean and float types together",
		},
		{
			name:   "error annotation with message",
			status: http.StatusOK,
			body:   "#error,boom from flux\n",
			want:   "influxdb: query failed: boom from flux",
		},
		{
			name:   "error annotation without message",
			status: http.StatusOK,
			body:   "#error\n",
			want:   "influxdb: query failed: influxdb returned an error",
		},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newQueryServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			m := NewManager(nil)
			t.Cleanup(m.Close)
			cfg := mustConfig(t, srv, "query-err-"+string(rune('a'+i)), "team")
			_, err := m.Query(ctx, cfg, `from(bucket: "telemetry")`)
			if err == nil || err.Error() != tc.want {
				t.Errorf("Query() error = %v, want %q", err, tc.want)
			}
		})
	}
}
