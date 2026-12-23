package dialect

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"omni-console/engine/internal/conn"
)

func TestClickHouseDialectUnit(t *testing.T) {
	d, err := MustGet(conn.TypeClickHouse)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if d.ID() != conn.TypeClickHouse {
		t.Fatalf("ID = %q", d.ID())
	}
	if conn.CategoryOf(conn.TypeClickHouse) != conn.CategoryDatabase {
		t.Fatalf("category = %q", conn.CategoryOf(conn.TypeClickHouse))
	}
	if got := d.EscapeIdent("a`b"); got != "`a``b`" {
		t.Fatalf("EscapeIdent = %q", got)
	}
	if got := d.Paginate("SELECT 1", 20, 10); !strings.Contains(got, "LIMIT 10 OFFSET 20") {
		t.Fatalf("Paginate = %q", got)
	}
	if got := chQuote("x"); got != "`x`" {
		t.Fatalf("chQuote = %q", got)
	}
	if !chIdentOk("col_1") || chIdentOk("f(x)") || chIdentOk("") {
		t.Fatal("chIdentOk mismatch")
	}

	caps := Capabilities["database"]["clickhouse"]
	if caps.Type != "clickhouse" || caps.Quote != "backtick" || !caps.Supports.DDL || !caps.Supports.Query || !caps.Supports.UserMgr {
		t.Fatalf("caps = %+v", caps)
	}
	if caps.Supports.Schema || caps.Supports.Trigger || caps.Supports.Check || caps.Supports.Procedure {
		t.Fatalf("caps 应声明无独立模式/触发器/检查约束/存储过程: %+v", caps.Supports)
	}
}

func TestClickHouseColumnMetaNormalization(t *testing.T) {
	cases := []struct {
		typ      string
		nullable bool
		base     string
	}{
		{"String", false, "String"},
		{"UInt64", false, "UInt64"},
		{"Nullable(String)", true, "String"},
		{"Nullable(Decimal(10, 2))", true, "Decimal(10, 2)"},
		{"LowCardinality(String)", false, "LowCardinality(String)"},
		{"LowCardinality(Nullable(String))", true, "String"},
		// 嵌套内部的可空不代表列本身可空
		{"Array(Nullable(String))", false, "Array(Nullable(String))"},
		{"Map(String, Nullable(UInt64))", false, "Map(String, Nullable(UInt64))"},
		{"Tuple(Nullable(String), UInt8)", false, "Tuple(Nullable(String), UInt8)"},
	}
	for _, tc := range cases {
		cm := chColumnMeta("c", tc.typ, "", "", "", 0)
		if cm.Nullable != tc.nullable || cm.DataType != tc.base || cm.RawType != tc.typ {
			t.Errorf("%s => nullable=%v dataType=%q rawType=%q", tc.typ, cm.Nullable, cm.DataType, cm.RawType)
		}
	}

	// default_expression 原样保留（字符串已带引号、函数已带括号）
	if cm := chColumnMeta("c", "Nullable(String)", "", `'n/a'`, "备注", 1); cm.Default != `'n/a'` || cm.Comment != "备注" || !cm.PrimaryKey {
		t.Errorf("meta = %+v", cm)
	}
	if cm := chColumnMeta("c", "DateTime", "", "now()", "", 0); cm.Default != "now()" {
		t.Errorf("default = %q", cm.Default)
	}
	if cm := chColumnMeta("c", "UInt64", "", "", "", 0); cm.Default != "" {
		t.Errorf("empty default should stay empty, got %q", cm.Default)
	}
}

func TestClickHousePrivilegeAndMaintenanceSQL(t *testing.T) {
	s, err := GranteesSQL(conn.TypeClickHouse)
	if err != nil || !strings.Contains(s, "system.users") {
		t.Fatalf("GranteesSQL = %q, %v", s, err)
	}
	gs := ParseGrantees(conn.TypeClickHouse, [][]any{{"default"}, {"omni"}})
	if len(gs) != 2 || gs[0].Note == "" || gs[1].Name != "omni" || gs[1].Note != "" {
		t.Fatalf("ParseGrantees = %+v", gs)
	}
	s, err = GrantsSQL(conn.TypeClickHouse, Grantee{Name: "omni"})
	if err != nil || !strings.Contains(s, "system.grants") || !strings.Contains(s, "toString(access_type)") {
		t.Fatalf("GrantsSQL = %q, %v", s, err)
	}
	grants := ParseGrants(conn.TypeClickHouse, [][]any{{"db.t", "SELECT", "YES"}})
	if len(grants) != 1 || grants[0].Object != "db.t" || grants[0].Privilege != "SELECT" || grants[0].Grantable != "YES" {
		t.Fatalf("ParseGrants = %+v", grants)
	}

	for _, tc := range []struct {
		priv string
		want string
	}{
		{"SELECT", "GRANT SELECT ON `db`.`t` TO `alice` WITH GRANT OPTION"},
		{"UPDATE", "GRANT ALTER UPDATE ON `db`.`t` TO `alice`"},
		{"DELETE", "GRANT ALTER DELETE ON `db`.`t` TO `alice`"},
		{"ALL", "GRANT ALL ON `db`.* TO `alice`"},
	} {
		req := &PrivReq{Grantee: "alice", Privilege: tc.priv, Database: "db", Table: "t", WithGrant: tc.priv == "SELECT"}
		if tc.priv == "ALL" {
			req.Table = ""
		}
		got, err := GrantSQL(conn.TypeClickHouse, req, false)
		if err != nil || got != tc.want {
			t.Errorf("%s => %q, %v (want %q)", tc.priv, got, err, tc.want)
		}
	}
	revoke, err := GrantSQL(conn.TypeClickHouse, &PrivReq{Grantee: "alice", Privilege: "DELETE", Database: "db", Table: "t"}, true)
	if err != nil || revoke != "REVOKE ALTER DELETE ON `db`.`t` FROM `alice`" {
		t.Fatalf("revoke = %q, %v", revoke, err)
	}
	if _, err := GrantSQL(conn.TypeClickHouse, &PrivReq{Grantee: "alice", Privilege: "REFERENCES", Database: "db"}, false); err == nil {
		t.Fatal("REFERENCES 应返回明确的不支持错误")
	}
	if _, err := GrantSQL(conn.TypeClickHouse, &PrivReq{Grantee: "alice", Privilege: "SELECT", Database: "db;DROP"}, false); err == nil {
		t.Fatal("非法库名应被拒绝")
	}

	ops := MaintenanceOpsOf(conn.TypeClickHouse)
	if len(ops) == 0 {
		t.Fatal("maintenance ops 为空")
	}
	for _, tc := range []struct{ op, want string }{
		{"optimize", "OPTIMIZE TABLE `db`.`t`"},
		{"optimizeFinal", "OPTIMIZE TABLE `db`.`t` FINAL"},
		{"optimizeDeduplicate", "OPTIMIZE TABLE `db`.`t` DEDUPLICATE"},
	} {
		stmts, err := BuildMaintenance(conn.TypeClickHouse, tc.op, "db", "t")
		if err != nil || len(stmts) != 1 || stmts[0] != tc.want {
			t.Errorf("%s => %v, %v", tc.op, stmts, err)
		}
	}
}

// clickHouseIntegrationConfig 从环境读取真实 ClickHouse 授权信息；未设置 OMNI_TEST_CLICKHOUSE_HOST 时跳过联调。
func clickHouseIntegrationConfig(t *testing.T) *conn.ConnConfig {
	t.Helper()
	host := strings.TrimSpace(os.Getenv("OMNI_TEST_CLICKHOUSE_HOST"))
	if host == "" {
		t.Skip("设置 OMNI_TEST_CLICKHOUSE_HOST 后运行 ClickHouse 真实实例联调测试")
	}
	env := func(key, def string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		return def
	}
	port, err := strconv.Atoi(env("OMNI_TEST_CLICKHOUSE_PORT", "8123"))
	if err != nil {
		t.Fatalf("非法端口: %v", err)
	}
	cfg := &conn.ConnConfig{
		Type: conn.TypeClickHouse, Category: conn.CategoryDatabase,
		Host: host, Port: port,
		User: env("OMNI_TEST_CLICKHOUSE_USER", "omni"), Password: env("OMNI_TEST_CLICKHOUSE_PASSWORD", "omni123"),
		Database: env("OMNI_TEST_CLICKHOUSE_DATABASE", "omni_demo"),
	}
	if proto := strings.TrimSpace(os.Getenv("OMNI_TEST_CLICKHOUSE_PROTOCOL")); proto != "" {
		cfg.Extra = map[string]string{"protocol": proto}
	}
	return cfg
}

func TestClickHouseIntegration(t *testing.T) {
	cfg := clickHouseIntegrationConfig(t)
	d := ClickHouseDialect{}
	db, err := d.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	scratch := fmt.Sprintf("omni_ch_dialect_it_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE DATABASE `"+scratch+"`"); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DROP DATABASE IF EXISTS `"+scratch+"`")
	}()
	setup := []string{
		"CREATE TABLE `" + scratch + "`.t (" +
			"id UInt64, " +
			"name Nullable(String) DEFAULT 'n/a' COMMENT '名称', " +
			"score Nullable(Decimal(10, 2)), " +
			"category LowCardinality(String) DEFAULT 'general', " +
			"tags Array(Nullable(String)), " +
			"created_at DateTime DEFAULT now()" +
			") ENGINE = MergeTree() ORDER BY id COMMENT '联调测试表'",
		"INSERT INTO `" + scratch + "`.t (id, name, score, category, tags) VALUES (1, 'alice', 12.50, 'a', ['x', NULL]), (2, NULL, NULL, 'b', [])",
		"CREATE VIEW `" + scratch + "`.v AS SELECT id, name FROM `" + scratch + "`.t",
		"CREATE MATERIALIZED VIEW `" + scratch + "`.mv ENGINE = MergeTree() ORDER BY id AS SELECT id, name FROM `" + scratch + "`.t",
		"ALTER TABLE `" + scratch + "`.t ADD INDEX idx_name name TYPE minmax GRANULARITY 1",
	}
	for _, q := range setup {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}

	dbs, err := d.Databases(ctx, db)
	if err != nil || !containsString(dbs, scratch) || !containsString(dbs, "system") {
		t.Fatalf("Databases = %v, %v", dbs, err)
	}
	if schemas, err := d.Schemas(ctx, db); err != nil || len(schemas) != 0 {
		t.Fatalf("Schemas = %v, %v", schemas, err)
	}

	tables, err := d.Tables(ctx, db, scratch)
	if err != nil {
		t.Fatalf("Tables: %v", err)
	}
	if len(tables) != 1 || tables[0].Name != "t" || tables[0].Type != "table" || tables[0].Engine == "" || tables[0].Comment != "联调测试表" {
		t.Fatalf("Tables = %+v", tables)
	}
	if tables[0].Rows != 2 {
		t.Errorf("system.tables 估算行数 = %d，期望 2", tables[0].Rows)
	}
	// schema 为空时按连接当前库查询
	if cur, err := d.Tables(ctx, db, ""); err != nil || len(cur) == 0 {
		t.Fatalf("Tables(currentDatabase) = %d, %v", len(cur), err)
	}

	cols, err := d.Columns(ctx, db, scratch, "t")
	if err != nil {
		t.Fatalf("Columns: %v", err)
	}
	if len(cols) != 6 {
		t.Fatalf("Columns(%d) = %+v", len(cols), cols)
	}
	byName := map[string]ColumnMeta{}
	for _, c := range cols {
		byName[c.Name] = c
	}
	if c := byName["name"]; !c.Nullable || c.DataType != "String" || c.RawType != "Nullable(String)" || c.Default != "'n/a'" || c.Comment != "名称" || c.PrimaryKey {
		t.Errorf("name meta = %+v", c)
	}
	if c := byName["score"]; !c.Nullable || c.DataType != "Decimal(10, 2)" || c.Default != "" {
		t.Errorf("score meta = %+v", c)
	}
	if c := byName["category"]; c.Nullable || c.RawType != "LowCardinality(String)" || c.Default != "'general'" {
		t.Errorf("category meta = %+v", c)
	}
	// Array(Nullable(String)) 的列本身不可空
	if c := byName["tags"]; c.Nullable || c.RawType != "Array(Nullable(String))" {
		t.Errorf("tags meta = %+v", c)
	}
	if c := byName["id"]; c.PrimaryKey != true || c.Nullable || c.DataType != "UInt64" {
		t.Errorf("id meta = %+v", c)
	}
	if c := byName["created_at"]; c.Default != "now()" || c.Nullable {
		t.Errorf("created_at meta = %+v", c)
	}

	views, err := d.Views(ctx, db, scratch)
	if err != nil || len(views) != 1 || views[0].Name != "v" || views[0].Type != "view" {
		t.Fatalf("Views = %+v, %v", views, err)
	}
	mvs, err := d.MaterializedViews(ctx, db, scratch)
	if err != nil || len(mvs) != 1 || mvs[0].Name != "mv" || mvs[0].Type != "matview" {
		t.Fatalf("MaterializedViews = %+v, %v", mvs, err)
	}

	ixs, err := d.Indexes(ctx, db, scratch, "t")
	if err != nil || len(ixs) != 1 || ixs[0].Name != "idx_name" || ixs[0].Method != "minmax" || len(ixs[0].Columns) != 1 || ixs[0].Columns[0] != "name" {
		t.Fatalf("Indexes = %+v, %v", ixs, err)
	}
	// 没有索引的表返回空数组而不是报错
	if empty, err := d.Indexes(ctx, db, scratch, "v"); err != nil || len(empty) != 0 {
		t.Fatalf("Indexes(view) = %v, %v", empty, err)
	}

	ddl, err := d.TableDDL(ctx, db, scratch, "t")
	if err != nil {
		t.Fatalf("TableDDL: %v", err)
	}
	for _, want := range []string{"CREATE TABLE", scratch, "MergeTree", "ORDER BY", "Nullable(String)", "COMMENT"} {
		if !strings.Contains(ddl, want) {
			t.Errorf("TableDDL 缺少 %q:\n%s", want, ddl)
		}
	}

	procs, err := d.Procedures(ctx, db, scratch)
	if err != nil || procs == nil {
		t.Fatalf("Procedures = %#v, %v", procs, err)
	}
	if fks, err := d.ForeignKeys(ctx, db, scratch, "t"); err != nil || fks == nil || len(fks) != 0 {
		t.Fatalf("ForeignKeys = %#v, %v", fks, err)
	}
	if cks, err := d.Checks(ctx, db, scratch, "t"); err != nil || cks == nil || len(cks) != 0 {
		t.Fatalf("Checks = %#v, %v", cks, err)
	}
	if trgs, err := d.Triggers(ctx, db, scratch, "t"); err != nil || trgs == nil || len(trgs) != 0 {
		t.Fatalf("Triggers = %#v, %v", trgs, err)
	}

	stats, err := d.Stats(ctx, db, cfg)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Version == "" || stats.UptimeSeconds == nil || stats.MaxConnections == nil || *stats.MaxConnections <= 0 {
		t.Errorf("Stats header = %+v", stats)
	}
	found := false
	for _, ds := range stats.Databases {
		if ds.Name == scratch {
			found = true
			if ds.Tables < 1 || ds.DataSize <= 0 || ds.TotalSize < ds.DataSize {
				t.Errorf("scratch stat = %+v", ds)
			}
		}
	}
	if !found {
		t.Errorf("Stats.Databases 缺少 %s: %+v", scratch, stats.Databases)
	}

	// 权限查询语句能在真实实例执行并解析（当前账号至少拥有 SHOW/SELECT 等授权）
	gq, err := GrantsSQL(conn.TypeClickHouse, Grantee{Name: cfg.User})
	if err != nil {
		t.Fatalf("GrantsSQL: %v", err)
	}
	rows, err := db.QueryContext(ctx, gq)
	if err != nil {
		t.Fatalf("query grants: %v\n%s", err, gq)
	}
	grants := scanGrantRows(t, rows)
	if len(grants) == 0 || grants[0].Privilege == "" {
		t.Errorf("grants = %+v", grants)
	}
	uq, err := GranteesSQL(conn.TypeClickHouse)
	if err != nil {
		t.Fatalf("GranteesSQL: %v", err)
	}
	urows, err := db.QueryContext(ctx, uq)
	if err != nil {
		t.Fatalf("query grantees: %v", err)
	}
	names := []string{}
	for urows.Next() {
		var n string
		if err := urows.Scan(&n); err != nil {
			t.Fatalf("scan grantee: %v", err)
		}
		names = append(names, n)
	}
	_ = urows.Close()
	if !containsString(names, cfg.User) {
		t.Errorf("grantees = %v，缺少当前用户 %s", names, cfg.User)
	}

	// 通过方言建连接测试能力的同一入口 Ping 也能成功
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("second ping: %v", err)
	}
}

func scanGrantRows(t *testing.T, rows interface {
	Next() bool
	Scan(...any) error
	Close() error
	Err() error
}) []Grant {
	t.Helper()
	defer rows.Close()
	raw := [][]any{}
	for rows.Next() {
		var a, b, c any
		if err := rows.Scan(&a, &b, &c); err != nil {
			t.Fatalf("scan grant row: %v", err)
		}
		raw = append(raw, []any{a, b, c})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("grants rows: %v", err)
	}
	return ParseGrants(conn.TypeClickHouse, raw)
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
