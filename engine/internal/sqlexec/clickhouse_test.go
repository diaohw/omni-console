package sqlexec

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

func chStrPtr(s string) *string { return &s }

func mustClickHouseDialect() dialect.Dialect {
	d, err := dialect.MustGet(conn.TypeClickHouse)
	if err != nil {
		panic(err)
	}
	return d
}

func TestClickHouseBuildAlterUnit(t *testing.T) {
	// 默认引擎 + 无主键：ORDER BY tuple()
	stmts, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{
		Schema: "analytics", Table: "events", Create: true,
		Columns: []ColumnChange{
			{Index: 0, Action: ActionAdd, Name: "id", Type: "UInt64", RawType: "UInt64"},
			{Index: 1, Action: ActionAdd, Name: "msg", Type: "String", Nullable: true, Default: chStrPtr(`'a''b'`), RawType: "Nullable(String)"},
		},
	})
	if err != nil || len(stmts) != 1 {
		t.Fatalf("create default engine: %v %v", stmts, err)
	}
	for _, want := range []string{"CREATE TABLE `analytics`.`events`", "`id` UInt64", "`msg` Nullable(String) DEFAULT 'a''b'", "ENGINE = MergeTree() ORDER BY tuple()"} {
		if !strings.Contains(stmts[0], want) {
			t.Errorf("create SQL missing %q:\n%s", want, stmts[0])
		}
	}
	if strings.Contains(stmts[0], "NOT NULL") || strings.Contains(stmts[0], "PRIMARY KEY (") {
		t.Errorf("ClickHouse 列定义不应包含 SQL 标准 NOT NULL/PRIMARY KEY 约束:\n%s", stmts[0])
	}

	// 主键 → ORDER BY；显式 ENGINE=... 前缀归一化；表注释；索引追加为 ALTER ADD INDEX
	stmts, err = BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{
		Schema: "analytics", Table: "orders", Create: true,
		Engine: "engine = MergeTree", Comment: chStrPtr("订单'表"),
		Columns: []ColumnChange{
			{Index: 0, Action: ActionAdd, Name: "id", Type: "UInt64", PrimaryKey: true, RawType: "UInt64"},
			{Index: 1, Action: ActionAdd, Name: "k", Type: "LowCardinality(String)", Nullable: true, RawType: "LowCardinality(Nullable(String))"},
			{Index: 2, Action: ActionAdd, Name: "tags", Type: "Array(String)", RawType: "Array(String)"},
			{Index: 3, Action: ActionAdd, Name: "amt", Type: "Decimal", RawType: "Decimal(10, 2)", Default: chStrPtr("0"), Comment: "金额"},
			{Index: 4, Action: ActionAdd, Name: "ts", Type: "DateTime", RawType: "DateTime", Default: chStrPtr("now()")},
		},
		Indexes: []IndexChange{
			{Index: 0, Action: ActionAdd, Name: "idx_ts", Method: "minmax", Columns: []string{"ts"}},
			{Index: 1, Action: ActionAdd, Name: "idx_expr", Expressions: []string{"lower(k)"}},
			{Index: 2, Action: ActionAdd, Name: "idx_default_method", Columns: []string{"amt"}},
		},
	})
	if err != nil || len(stmts) != 4 {
		t.Fatalf("create with indexes: %v %v", stmts, err)
	}
	create := stmts[0]
	for _, want := range []string{
		"ENGINE = MergeTree() ORDER BY (`id`)", "COMMENT '订单''表'",
		"`id` UInt64", "`k` LowCardinality(Nullable(String))", "`tags` Array(String)",
		"`amt` Decimal(10, 2) DEFAULT 0 COMMENT '金额'", "`ts` DateTime DEFAULT now()",
	} {
		if !strings.Contains(create, want) {
			t.Errorf("create SQL missing %q:\n%s", want, create)
		}
	}
	wantIx := []string{
		"ALTER TABLE `analytics`.`orders` ADD INDEX `idx_ts` `ts` TYPE minmax GRANULARITY 1",
		"ALTER TABLE `analytics`.`orders` ADD INDEX `idx_expr` lower(k) TYPE minmax GRANULARITY 1",
		"ALTER TABLE `analytics`.`orders` ADD INDEX `idx_default_method` `amt` TYPE minmax GRANULARITY 1",
	}
	for i, want := range wantIx {
		if stmts[i+1] != want {
			t.Errorf("index stmt %d = %q, want %q", i+1, stmts[i+1], want)
		}
	}

	// 非 MergeTree 引擎不写 ORDER BY；无括号自动补 ()
	stmts, err = BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{
		Schema: "analytics", Table: "mem", Create: true, Engine: "Memory ()",
		Columns: []ColumnChange{{Index: 0, Action: ActionAdd, Name: "id", Type: "UInt32", RawType: "UInt32"}},
	})
	if err != nil || len(stmts) != 1 || !strings.Contains(stmts[0], "ENGINE = Memory ()") || strings.Contains(stmts[0], "ORDER BY") {
		t.Fatalf("Memory engine: %v %v", stmts, err)
	}

	// ADD / MODIFY / RENAME / DROP / DROP INDEX / 表注释：按顺序生成
	stmts, err = BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{
		Schema: "analytics", Table: "events", Comment: chStrPtr("新注释"),
		Columns: []ColumnChange{
			{Index: 0, Action: ActionDrop, Name: "old"},
			{Index: 1, Action: ActionModify, Name: "title", OldName: "name", Type: "String", Nullable: true, RawType: "Nullable(String)", Default: chStrPtr("'anon'"), Comment: "标题"},
			{Index: 2, Action: ActionModify, Name: "score", Type: "UInt32", RawType: "UInt32", Default: chStrPtr("42"), Comment: "分数"},
			{Index: 3, Action: ActionAdd, Name: "note", Type: "String", RawType: "String", Default: chStrPtr("''"), Comment: "备注"},
			{Index: 4, Action: ActionAdd, Name: "ok", Type: "UInt8", RawType: "UInt8"},
		},
		Indexes: []IndexChange{
			{Index: 0, Action: ActionDrop, Name: "idx_old"},
			{Index: 1, Action: ActionAdd, Name: "idx_score", Method: "minmax", Columns: []string{"score"}},
		},
	})
	if err != nil {
		t.Fatalf("alter: %v", err)
	}
	wantStmts := []string{
		"ALTER TABLE `analytics`.`events` DROP COLUMN `old`",
		"ALTER TABLE `analytics`.`events` RENAME COLUMN `name` TO `title`",
		"ALTER TABLE `analytics`.`events` ADD COLUMN `note` String DEFAULT '' COMMENT '备注'",
		"ALTER TABLE `analytics`.`events` ADD COLUMN `ok` UInt8",
		"ALTER TABLE `analytics`.`events` MODIFY COLUMN `title` Nullable(String) DEFAULT 'anon' COMMENT '标题'",
		"ALTER TABLE `analytics`.`events` MODIFY COLUMN `score` UInt32 DEFAULT 42 COMMENT '分数'",
		"ALTER TABLE `analytics`.`events` DROP INDEX `idx_old`",
		"ALTER TABLE `analytics`.`events` ADD INDEX `idx_score` `score` TYPE minmax GRANULARITY 1",
		"ALTER TABLE `analytics`.`events` MODIFY COMMENT '新注释'",
	}
	if len(stmts) != len(wantStmts) {
		t.Fatalf("alter stmts(%d) = %v", len(stmts), stmts)
	}
	for i, want := range wantStmts {
		if stmts[i] != want {
			t.Errorf("alter stmt %d\n got: %s\nwant: %s", i, stmts[i], want)
		}
	}

	// 仅改表注释也可执行
	stmts, err = BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "analytics", Table: "events", Comment: chStrPtr("only")})
	if err != nil || len(stmts) != 1 || stmts[0] != "ALTER TABLE `analytics`.`events` MODIFY COMMENT 'only'" {
		t.Fatalf("only comment: %v %v", stmts, err)
	}

	// 类型安全与不支持的特性
	if _, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "a", Table: "t", Create: true}); err == nil {
		t.Error("create without columns should error")
	}
	for _, c := range []ColumnChange{
		{Action: ActionAdd, Name: "bad", RawType: "String; DROP TABLE x"},
		{Action: ActionAdd, Name: "bad", RawType: "String`"},
		{Action: ActionAdd, Name: "bad", Type: "String; DROP TABLE x"},
		{Action: ActionAdd, Name: "bad", RawType: "String", Default: chStrPtr("x\ny")},
		{Action: ActionAdd, Name: "bad;", RawType: "String"},
	} {
		if _, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "a", Table: "t", Create: true, Columns: []ColumnChange{c}}); err == nil {
			t.Errorf("unsafe column %+v should be rejected", c)
		}
	}
	base := &TableAlterReq{
		Schema: "a", Table: "t", Create: true,
		Columns: []ColumnChange{{Action: ActionAdd, Name: "id", RawType: "UInt64"}},
	}
	if _, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "a", Table: "t", Create: true, Columns: base.Columns,
		Indexes: []IndexChange{{Action: ActionAdd, Name: "u", Unique: true, Columns: []string{"id"}}}}); err == nil || !strings.Contains(err.Error(), "唯一索引") {
		t.Errorf("unique index err = %v", err)
	}
	if _, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "a", Table: "t",
		ForeignKeys: []ForeignKeyChange{{Action: ActionAdd, Name: "fk", Column: "a", RefTable: "b", RefColumn: "id"}}}); err == nil || !strings.Contains(err.Error(), "外键") {
		t.Errorf("foreign key err = %v", err)
	}
	if _, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "a", Table: "t",
		Checks: []CheckChange{{Action: ActionAdd, Name: "ck", Expression: "id > 0"}}}); err == nil || !strings.Contains(err.Error(), "检查约束") {
		t.Errorf("check err = %v", err)
	}
	if _, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "a", Table: "t",
		Triggers: []TriggerChange{{Action: ActionDrop, Name: "trg"}}}); err == nil || !strings.Contains(err.Error(), "触发器") {
		t.Errorf("trigger err = %v", err)
	}
	if _, err := BuildAlterStatements(conn.TypeClickHouse, &TableAlterReq{Schema: "a", Table: "t", Create: true,
		Engine:  "MergeTree; DROP DATABASE x",
		Columns: base.Columns}); err == nil {
		t.Error("unsafe engine should be rejected")
	}
}

func TestClickHouseColumnTypeConversionUnit(t *testing.T) {
	cases := []struct {
		c    ColumnChange
		want string
	}{
		{ColumnChange{Name: "a", RawType: "String", Nullable: true}, "Nullable(String)"},
		{ColumnChange{Name: "a", RawType: "Nullable(String)", Nullable: true}, "Nullable(String)"},
		{ColumnChange{Name: "a", RawType: "Nullable(String)", Nullable: false}, "String"},
		{ColumnChange{Name: "a", RawType: "LowCardinality(String)", Nullable: true}, "LowCardinality(Nullable(String))"},
		{ColumnChange{Name: "a", RawType: "LowCardinality(Nullable(String))", Nullable: true}, "LowCardinality(Nullable(String))"},
		{ColumnChange{Name: "a", RawType: "LowCardinality(Nullable(String))", Nullable: false}, "LowCardinality(String)"},
		{ColumnChange{Name: "a", Type: "Array(Nullable(String))"}, "Array(Nullable(String))"},
		{ColumnChange{Name: "a", Type: "Nullable(Array(String))", Nullable: false}, "Array(String)"},
		{ColumnChange{Name: "a", Type: "Decimal", Length: 10, Scale: 2, Nullable: true}, "Nullable(Decimal(10,2))"},
		{ColumnChange{Name: "a", Type: "VARCHAR"}, "String"},
		{ColumnChange{Name: "a", Type: "Enum8('a' = 1)"}, "Enum8('a' = 1)"},
		// 表设计器下拉提交的是小写名，必须规范化成 ClickHouse 区分大小写的类型名
		{ColumnChange{Name: "a", Type: "string", Nullable: true}, "Nullable(String)"},
		{ColumnChange{Name: "a", Type: "uint64"}, "UInt64"},
		{ColumnChange{Name: "a", Type: "float32", Nullable: true}, "Nullable(Float32)"},
		{ColumnChange{Name: "a", Type: "bool"}, "Bool"},
		{ColumnChange{Name: "a", Type: "date"}, "Date"},
		{ColumnChange{Name: "a", Type: "date32"}, "Date32"},
		{ColumnChange{Name: "a", Type: "datetime"}, "DateTime"},
		{ColumnChange{Name: "a", Type: "datetime64"}, "DateTime64(3)"},
		{ColumnChange{Name: "a", Type: "datetime64", Length: 6}, "DateTime64(6)"},
		{ColumnChange{Name: "a", Type: "datetime64(9)", Nullable: true}, "Nullable(DateTime64(9))"},
		{ColumnChange{Name: "a", Type: "decimal"}, "Decimal(18,4)"},
		{ColumnChange{Name: "a", Type: "decimal", Length: 12, Nullable: true}, "Nullable(Decimal(12))"},
		{ColumnChange{Name: "a", Type: "json"}, "JSON"},
		{ColumnChange{Name: "a", Type: "uuid", Nullable: true}, "Nullable(UUID)"},
		{ColumnChange{Name: "a", Type: "array"}, "Array(String)"},
		{ColumnChange{Name: "a", Type: "array(string)"}, "Array(String)"},
		{ColumnChange{Name: "a", Type: "map(string,uint64)"}, "Map(String,UInt64)"},
		{ColumnChange{Name: "a", Type: "tuple"}, "Tuple(String)"},
		{ColumnChange{Name: "a", Type: "lowcardinality", Nullable: true}, "LowCardinality(Nullable(String))"},
		{ColumnChange{Name: "a", Type: "lowcardinality", Nullable: false}, "LowCardinality(String)"},
		{ColumnChange{Name: "a", Type: "int16", Nullable: true}, "Nullable(Int16)"},
		{ColumnChange{Name: "a", Type: "enum8('String' = 1)"}, "Enum8('String' = 1)"},
		{ColumnChange{Name: "a", RawType: "nullable(decimal(10, 2))", Nullable: true}, "Nullable(Decimal(10, 2))"},
		{ColumnChange{Name: "a", RawType: "array(nullable(string))"}, "Array(Nullable(String))"},
	}
	for _, tc := range cases {
		got, err := chColumnType(tc.c)
		if err != nil || got != tc.want {
			t.Errorf("%+v => %q, %v (want %q)", tc.c, got, err, tc.want)
		}
	}
	for _, c := range []ColumnChange{
		{Name: "a", RawType: "Array(String)", Nullable: true},
		{Name: "a", RawType: "Map(String, UInt64)", Nullable: true},
		{Name: "a"},
	} {
		if got, err := chColumnType(c); err == nil {
			t.Errorf("%+v should error, got %q", c, got)
		}
	}
}

func TestClickHouseTableDataSQLUnit(t *testing.T) {
	ins := buildClickHouseInsert(mustClickHouseDialect(), "`db`.`t`", []string{"id", "name"}, []any{float64(7), "a'b\\c"})
	want := "INSERT INTO `db`.`t` (`id`, `name`) VALUES (7, 'a''b\\\\c')"
	if ins != want {
		t.Errorf("insert = %q, want %q", ins, want)
	}
	// 反斜杠转义后不能导致注入：换行与控制字符被转义
	ins = buildClickHouseInsert(mustClickHouseDialect(), "`t`", []string{"s"}, []any{"x'\\\n\r\t\x00 OR 1=1"})
	if strings.Contains(ins, "\n") || strings.Contains(ins, "\x00") || !strings.Contains(ins, `\n`) {
		t.Errorf("control chars not escaped: %q", ins)
	}

	d := mustClickHouseDialect()
	upd := buildClickHouseUpdate(d, "`db`.`t`", map[string]any{"name": "new'x", "id": float64(3)}, map[string]any{"name": nil, "id": float64(3)})
	wantUpd := "ALTER TABLE `db`.`t` UPDATE `id` = 3, `name` = 'new''x' WHERE `id` = 3 AND `name` IS NULL SETTINGS mutations_sync = 1"
	if upd != wantUpd {
		t.Errorf("update = %q, want %q", upd, wantUpd)
	}
	del := buildClickHouseDelete(d, "`db`.`t`", map[string]any{"name": "a\\b", "id": float64(9)})
	wantDel := "ALTER TABLE `db`.`t` DELETE WHERE `id` = 9 AND `name` = 'a\\\\b' SETTINGS mutations_sync = 1"
	if del != wantDel {
		t.Errorf("delete = %q, want %q", del, wantDel)
	}
	if got := chFormatValue(true); got != "1" {
		t.Errorf("bool = %q", got)
	}
	if got := chFormatValue(nil); got != "NULL" {
		t.Errorf("nil = %q", got)
	}
}

func TestClickHouseSyncSQLUnit(t *testing.T) {
	// upsert 必须拆两步
	if _, err := BuildSyncStatement(conn.TypeClickHouse, "`db`.`dst`", []string{"id", "name"}, []string{"id"}, []any{int64(1), "a"}, "upsert"); err == nil {
		t.Error("single-statement upsert should error for ClickHouse")
	}
	ins, err := BuildSyncStatement(conn.TypeClickHouse, "`db`.`dst`", []string{"id", "name", "flag", "n"}, []string{"id"},
		[]any{uint64(1), "a'b\\c\n", true, nil}, "insert")
	wantIns := "INSERT INTO `db`.`dst` (`id`, `name`, `flag`, `n`) VALUES (1, 'a''b\\\\c\\n', 1, NULL)"
	if err != nil || ins != wantIns {
		t.Fatalf("insert = %q, %v", ins, err)
	}
	del, err := BuildSyncDeleteStatement("`db`.`dst`", []string{"id", "name", "code"}, []string{"id", "name"},
		[]any{uint64(5), nil, "x"})
	wantDel := "ALTER TABLE `db`.`dst` DELETE WHERE `id` = 5 AND `name` IS NULL SETTINGS mutations_sync = 1"
	if err != nil || del != wantDel {
		t.Fatalf("delete = %q, %v", del, err)
	}
	if _, err := BuildSyncDeleteStatement("`db`.`dst`", []string{"id"}, []string{"id"}, []any{int64(1), "extra"}); err == nil {
		t.Error("cols/row length mismatch should error")
	}
	if _, err := BuildSyncDeleteStatement("`db`.`dst`", []string{"id"}, []string{"nope"}, []any{int64(1)}); err == nil {
		t.Error("missing key column should error")
	}
	stmts, err := buildSyncRowStatements(conn.TypeClickHouse, "`db`.`dst`", []string{"id", "name"}, []string{"id"}, []any{int64(2), "bob"}, "upsert")
	if err != nil || len(stmts) != 2 || !strings.HasPrefix(stmts[0], "ALTER TABLE `db`.`dst` DELETE WHERE") || !strings.HasPrefix(stmts[1], "INSERT INTO `db`.`dst`") {
		t.Fatalf("upsert phase stmts = %v, %v", stmts, err)
	}
	stmts, err = buildSyncRowStatements(conn.TypeClickHouse, "`db`.`dst`", []string{"id", "name"}, []string{"id"}, []any{int64(2), "bob"}, "insert")
	if err != nil || len(stmts) != 1 || !strings.HasPrefix(stmts[0], "INSERT INTO") {
		t.Fatalf("insert stmts = %v, %v", stmts, err)
	}
	// 时间字符串归一（结果集把 DateTime 归一为 RFC3339）
	for _, tc := range []struct {
		in   any
		want string
	}{
		{uint64(18446744073709551615), "18446744073709551615"},
		{int32(-5), "-5"},
		{float64(1.5), "1.5"},
		{"2025-06-24T10:27:33Z", "'2025-06-24 10:27:33'"},
		{"plain", "'plain'"},
		{nil, "NULL"},
	} {
		if got := literalForCH(tc.in); got != tc.want {
			t.Errorf("literalForCH(%#v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func chExecConfig(t *testing.T) *conn.ConnConfig {
	t.Helper()
	host := strings.TrimSpace(os.Getenv("OMNI_TEST_CLICKHOUSE_HOST"))
	if host == "" {
		t.Skip("设置 OMNI_TEST_CLICKHOUSE_HOST 后运行 ClickHouse 执行引擎联调测试")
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

func chQueryStrings(t *testing.T, e *Executor, ctx context.Context, cfg *conn.ConnConfig, query string, args ...string) [][]string {
	t.Helper()
	rs, err := e.Query(ctx, cfg, query, 1000, args...)
	if err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	out := make([][]string, len(rs.Rows))
	for i, row := range rs.Rows {
		vals := make([]string, len(row))
		for j, v := range row {
			if v == nil {
				vals[j] = "<nil>"
			} else {
				vals[j] = fmt.Sprint(v)
			}
		}
		out[i] = vals
	}
	return out
}

func TestClickHouseSqlexecIntegration(t *testing.T) {
	cfg := chExecConfig(t)
	e := NewExecutor(nil)
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	scratch := fmt.Sprintf("omni_ch_sqlexec_it_%d", time.Now().UnixNano())
	if _, err := e.Exec(ctx, cfg, "CREATE DATABASE `"+scratch+"`"); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer ccancel()
		_, _ = e.Exec(cctx, cfg, "DROP DATABASE IF EXISTS `"+scratch+"`")
	}()
	tableRef := func(table string) TableRef { return TableRef{Schema: scratch, Table: table} }

	// ---- 1. 设计表：新建（主键 → ORDER BY，Nullable 用类型表达，表/列注释、data skipping index）----
	createRes, err := e.AlterTable(ctx, cfg, &TableAlterReq{
		Schema: scratch, Table: "t", Create: true, Engine: "MergeTree", Comment: chStrPtr("sqlexec 联调表"),
		Columns: []ColumnChange{
			{Index: 0, Action: ActionAdd, Name: "id", Type: "UInt64", RawType: "UInt64", PrimaryKey: true},
			{Index: 1, Action: ActionAdd, Name: "name", Type: "String", RawType: "Nullable(String)", Nullable: true, Default: chStrPtr("'anon'"), Comment: "名称"},
			{Index: 2, Action: ActionAdd, Name: "amount", Type: "Decimal", RawType: "Nullable(Decimal(10, 2))", Nullable: true},
			{Index: 3, Action: ActionAdd, Name: "tags", Type: "Array(String)", RawType: "Array(String)"},
			{Index: 4, Action: ActionAdd, Name: "created_at", Type: "DateTime", RawType: "DateTime", Default: chStrPtr("now()")},
		},
		Indexes: []IndexChange{{Index: 0, Action: ActionAdd, Name: "idx_created", Method: "minmax", Columns: []string{"created_at"}}},
	}, scratch)
	if err != nil {
		t.Fatalf("AlterTable create: %v", err)
	}
	if len(createRes.Statements) != 2 || !strings.Contains(createRes.Statements[0], "ORDER BY (`id`)") {
		t.Fatalf("create statements = %v", createRes.Statements)
	}

	cols := func(table string) []ColumnMetaAlias {
		t.Helper()
		raw, err := e.Columns(ctx, cfg, scratch, table)
		if err != nil {
			t.Fatalf("Columns(%s): %v", table, err)
		}
		out := make([]ColumnMetaAlias, len(raw))
		for i, c := range raw {
			out[i] = ColumnMetaAlias{Name: c.Name, RawType: c.RawType, Nullable: c.Nullable, PrimaryKey: c.PrimaryKey, Default: c.Default, Comment: c.Comment}
		}
		return out
	}
	colByName := func(table, name string) ColumnMetaAlias {
		t.Helper()
		for _, c := range cols(table) {
			if c.Name == name {
				return c
			}
		}
		t.Fatalf("column %s.%s not found", table, name)
		return ColumnMetaAlias{}
	}
	if c := colByName("t", "name"); c.RawType != "Nullable(String)" || !c.Nullable || c.Default != "'anon'" || c.Comment != "名称" {
		t.Errorf("name column = %+v", c)
	}
	if c := colByName("t", "amount"); c.RawType != "Nullable(Decimal(10, 2))" || !c.Nullable {
		t.Errorf("amount column = %+v", c)
	}
	if c := colByName("t", "tags"); c.RawType != "Array(String)" || c.Nullable {
		t.Errorf("tags column = %+v", c)
	}
	if c := colByName("t", "created_at"); c.Default != "now()" || c.PrimaryKey {
		t.Errorf("created_at column = %+v", c)
	}
	if c := colByName("t", "id"); !c.PrimaryKey {
		t.Errorf("id should be primary key: %+v", c)
	}
	ixs, err := e.Indexes(ctx, cfg, scratch, "t")
	if err != nil || len(ixs) != 1 || ixs[0].Name != "idx_created" || ixs[0].Method != "minmax" {
		t.Fatalf("Indexes = %+v, %v", ixs, err)
	}
	tablesMeta, err := e.Tables(ctx, cfg, scratch)
	if err != nil || len(tablesMeta) != 1 || tablesMeta[0].Comment != "sqlexec 联调表" || tablesMeta[0].Engine == "" {
		t.Fatalf("Tables = %+v, %v", tablesMeta, err)
	}
	ddlText, err := e.TableDDL(ctx, cfg, scratch, "t")
	if err != nil || !strings.Contains(ddlText, "CREATE TABLE") || !strings.Contains(ddlText, "ORDER BY id") {
		t.Fatalf("TableDDL = %q, %v", ddlText, err)
	}

	// ---- 2. 行数据：InsertRow / PageTable / UpdateRow / DeleteRow ----
	if _, err := e.InsertRow(ctx, cfg, scratch, "t", []string{"id", "name", "amount"}, []any{float64(1), "O'Reilly\\x\nline", float64(12.5)}); err != nil {
		t.Fatalf("InsertRow 1: %v", err)
	}
	if _, err := e.InsertRow(ctx, cfg, scratch, "t", []string{"id", "name"}, []any{float64(2), nil}); err != nil {
		t.Fatalf("InsertRow 2: %v", err)
	}
	if _, err := e.InsertRow(ctx, cfg, scratch, "t", []string{"id", "amount"}, []any{int64(3), float64(7.75)}); err != nil {
		t.Fatalf("InsertRow 3: %v", err)
	}
	// 复合类型 Array 用原生 SQL 插入（UI 表单只产生标量值）
	if _, err := e.Exec(ctx, cfg, "INSERT INTO `"+scratch+"`.`t` (`id`, `amount`, `tags`) VALUES (4, 4.25, ['x', NULL])"); err != nil {
		t.Fatalf("insert array row: %v", err)
	}
	page, err := e.PageTable(ctx, cfg, scratch, "t", 0, 2, nil, "ORDER BY id")
	if err != nil {
		t.Fatalf("PageTable: %v", err)
	}
	if page.Total != 4 || len(page.Rows) != 2 || len(page.Columns) != 5 {
		t.Fatalf("PageTable page1: total=%d rows=%d cols=%d", page.Total, len(page.Rows), len(page.Columns))
	}
	if fmt.Sprint(page.Rows[0][0]) != "1" || fmt.Sprint(page.Rows[0][1]) != "O'Reilly\\x\nline" || fmt.Sprint(page.Rows[0][2]) != "12.5" {
		t.Errorf("page1 row0 = %#v", page.Rows[0])
	}
	if page.Rows[1][1] != nil {
		t.Errorf("page1 row1 name should be nil, got %#v", page.Rows[1][1])
	}
	page2, err := e.PageTable(ctx, cfg, scratch, "t", 2, 10, nil, "ORDER BY id")
	if err != nil || len(page2.Rows) != 2 || fmt.Sprint(page2.Rows[0][0]) != "3" || fmt.Sprint(page2.Rows[1][0]) != "4" {
		t.Fatalf("PageTable page2 = %+v, %v", page2, err)
	}
	t.Logf("array cell display: %#v (type %T)", page2.Rows[1][3], page2.Rows[1][3])
	// 分页不带 ORDER BY 也能工作；过滤条件
	filtered, err := e.PageTable(ctx, cfg, scratch, "t", 0, 10, map[string]string{"name": "Reill"})
	if err != nil || filtered.Total != 1 || len(filtered.Rows) != 1 {
		t.Fatalf("PageTable filter = %+v, %v", filtered, err)
	}

	if _, err := e.UpdateRow(ctx, cfg, scratch, "t", map[string]any{"name": "updated\\ok 'q'", "amount": float64(99.25)}, map[string]any{"id": float64(1)}); err != nil {
		t.Fatalf("UpdateRow: %v", err)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT name, amount FROM `"+scratch+"`.`t` WHERE id = 1"); len(rows) != 1 || rows[0][0] != "updated\\ok 'q'" || rows[0][1] != "99.25" {
		t.Fatalf("after update row1 = %v", rows)
	}
	// NULL 条件（IS NULL）只命中第 2 行
	if _, err := e.UpdateRow(ctx, cfg, scratch, "t", map[string]any{"amount": float64(7.5)}, map[string]any{"name": nil, "id": float64(2)}); err != nil {
		t.Fatalf("UpdateRow NULL: %v", err)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT id, name, amount FROM `"+scratch+"`.`t` WHERE amount = 7.5"); len(rows) != 1 || rows[0][0] != "2" || rows[0][1] != "<nil>" {
		t.Fatalf("after update row2 = %v", rows)
	}
	if _, err := e.DeleteRow(ctx, cfg, scratch, "t", map[string]any{"id": float64(4)}); err != nil {
		t.Fatalf("DeleteRow: %v", err)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT count() FROM `"+scratch+"`.`t`"); rows[0][0] != "3" {
		t.Fatalf("count after delete = %v", rows)
	}
	// 缺少 WHERE 的保护
	if _, err := e.UpdateRow(ctx, cfg, scratch, "t", map[string]any{"name": "x"}, nil); err == nil {
		t.Error("UpdateRow without WHERE should error")
	}
	if _, err := e.DeleteRow(ctx, cfg, scratch, "t", nil); err == nil {
		t.Error("DeleteRow without WHERE should error")
	}

	// ---- 3. 结构变更：重命名 + 修改 + 新增 + 表注释 + 索引增删 ----
	if _, err := e.AlterTable(ctx, cfg, &TableAlterReq{
		Schema: scratch, Table: "alter_t", Create: true, Engine: "MergeTree", Comment: chStrPtr("alter 测试"),
		Columns: []ColumnChange{
			{Index: 0, Action: ActionAdd, Name: "id", RawType: "UInt64", Type: "UInt64", PrimaryKey: true},
			{Index: 1, Action: ActionAdd, Name: "name", RawType: "Nullable(String)", Type: "String", Nullable: true, Default: chStrPtr("'anon'"), Comment: "名称"},
			{Index: 2, Action: ActionAdd, Name: "score", RawType: "UInt32", Type: "UInt32", Default: chStrPtr("0")},
			{Index: 3, Action: ActionAdd, Name: "created_at", RawType: "DateTime", Type: "DateTime", Default: chStrPtr("now()")},
		},
	}, scratch); err != nil {
		t.Fatalf("create alter_t: %v", err)
	}
	if res, err := e.AlterTable(ctx, cfg, &TableAlterReq{
		Schema: scratch, Table: "alter_t", Comment: chStrPtr("改后注释"),
		Columns: []ColumnChange{
			{Index: 0, Action: ActionModify, Name: "title", OldName: "name", RawType: "Nullable(String)", Type: "String", Nullable: true, Default: chStrPtr("'anon'"), Comment: "标题"},
			{Index: 1, Action: ActionModify, Name: "score", RawType: "UInt32", Type: "UInt32", Default: chStrPtr("7"), Comment: "分数"},
			{Index: 2, Action: ActionAdd, Name: "note", RawType: "String", Type: "String", Default: chStrPtr("''"), Comment: "备注"},
		},
		Indexes: []IndexChange{{Index: 0, Action: ActionAdd, Name: "idx_score", Method: "minmax", Columns: []string{"score"}}},
	}, scratch); err != nil {
		t.Fatalf("alter alter_t: %v", err)
	} else {
		t.Logf("alter statements: %v", res.Statements)
	}
	if c := colByName("alter_t", "title"); c.RawType != "Nullable(String)" || c.Default != "'anon'" || c.Comment != "标题" {
		t.Errorf("title column = %+v", c)
	}
	if c := colByName("alter_t", "note"); c.Comment != "备注" || c.Default != "''" {
		t.Errorf("note column = %+v", c)
	}
	if c := colByName("alter_t", "score"); c.Comment != "分数" || c.Default != "7" {
		t.Errorf("score column = %+v", c)
	}
	for _, c := range cols("alter_t") {
		if c.Name == "name" {
			t.Errorf("old column name still exists: %+v", c)
		}
	}
	if ixs, err := e.Indexes(ctx, cfg, scratch, "alter_t"); err != nil || len(ixs) != 1 || ixs[0].Name != "idx_score" {
		t.Fatalf("alter_t indexes = %+v, %v", ixs, err)
	}
	tablesMeta, _ = e.Tables(ctx, cfg, scratch)
	foundComment := false
	for _, tm := range tablesMeta {
		if tm.Name == "alter_t" {
			foundComment = tm.Comment == "改后注释"
		}
	}
	if !foundComment {
		t.Errorf("alter_t comment not updated: %+v", tablesMeta)
	}

	// ---- 4. 快照 → 结构化定义 → DDL 重建新表（结构同步基础）----
	def, err := e.SnapshotTable(ctx, cfg, scratch, "alter_t")
	if err != nil {
		t.Fatalf("SnapshotTable: %v", err)
	}
	if len(def.Columns) != 5 || len(def.Indexes) != 1 || def.Comment != "改后注释" || def.Engine == "" {
		t.Fatalf("snapshot = %+v", def)
	}
	// 快照 JSON 往返
	roundDef, err := UnmarshalDefinition(MarshalDefinition(def))
	if err != nil || roundDef == nil {
		t.Fatalf("snapshot JSON roundtrip: %v", err)
	}
	roundDef.Table = "alter_t_snap"
	def = roundDef
	recreate, err := DefinitionToDDL(conn.TypeClickHouse, def)
	if err != nil {
		t.Fatalf("DefinitionToDDL: %v", err)
	}
	for _, st := range strings.Split(recreate, ";\n") {
		if strings.TrimSpace(st) == "" {
			continue
		}
		if _, err := e.Exec(ctx, cfg, st, scratch); err != nil {
			t.Fatalf("recreate statement failed: %v\n%s", err, recreate)
		}
	}
	if c := colByName("alter_t_snap", "title"); c.RawType != "Nullable(String)" || c.Default != "'anon'" || c.Comment != "标题" {
		t.Errorf("snapshot rebuilt title column = %+v", c)
	}
	if c := colByName("alter_t_snap", "score"); c.RawType != "UInt32" || c.Default != "7" || c.Comment != "分数" || c.PrimaryKey {
		t.Errorf("snapshot rebuilt score column = %+v", c)
	}
	if ixs, err := e.Indexes(ctx, cfg, scratch, "alter_t_snap"); err != nil || len(ixs) != 1 || ixs[0].Name != "idx_score" || ixs[0].Method != "minmax" {
		t.Fatalf("snapshot rebuilt indexes = %+v, %v", ixs, err)
	}
	tablesMeta, _ = e.Tables(ctx, cfg, scratch)
	foundSnap := false
	for _, tm := range tablesMeta {
		if tm.Name == "alter_t_snap" {
			foundSnap = true
			if tm.Comment != "改后注释" || tm.Engine != "MergeTree" {
				t.Errorf("alter_t_snap meta = %+v", tm)
			}
		}
	}
	if !foundSnap {
		t.Errorf("alter_t_snap not listed in %+v", tablesMeta)
	}

	// 删字段 + 删索引
	if _, err := e.AlterTable(ctx, cfg, &TableAlterReq{
		Schema: scratch, Table: "alter_t",
		Columns: []ColumnChange{{Index: 0, Action: ActionDrop, Name: "note"}},
		Indexes: []IndexChange{{Index: 0, Action: ActionDrop, Name: "idx_score"}},
	}, scratch); err != nil {
		t.Fatalf("drop column/index: %v", err)
	}
	if ixs, err := e.Indexes(ctx, cfg, scratch, "alter_t"); err != nil || len(ixs) != 0 {
		t.Fatalf("after drop index: %+v, %v", ixs, err)
	}
	for _, c := range cols("alter_t") {
		if c.Name == "note" {
			t.Errorf("note column should be dropped")
		}
	}
	if len(cols("alter_t")) != 4 {
		t.Errorf("alter_t columns = %+v", cols("alter_t"))
	}

	// ---- 5. 数据同步（ClickHouse upsert = 按主键 DELETE mutation + INSERT，先 dryRun）----
	for _, tbl := range []string{"sync_src", "sync_dst"} {
		if _, err := e.Exec(ctx, cfg, "CREATE TABLE `"+scratch+"`.`"+tbl+"` (`id` UInt64, `name` Nullable(String), `amount` Nullable(Decimal(10, 2))) ENGINE = MergeTree() ORDER BY id"); err != nil {
			t.Fatalf("create %s: %v", tbl, err)
		}
	}
	// 源：3 行（含 NULL、反斜杠/单引号、Decimal）
	if _, err := e.InsertRow(ctx, cfg, scratch, "sync_src", []string{"id", "name", "amount"}, []any{float64(1), "alice", float64(1.25)}); err != nil {
		t.Fatalf("src row1: %v", err)
	}
	if _, err := e.InsertRow(ctx, cfg, scratch, "sync_src", []string{"id", "name", "amount"}, []any{float64(2), nil, nil}); err != nil {
		t.Fatalf("src row2: %v", err)
	}
	if _, err := e.InsertRow(ctx, cfg, scratch, "sync_src", []string{"id", "name", "amount"}, []any{float64(3), "c\\d'e", nil}); err != nil {
		t.Fatalf("src row3: %v", err)
	}
	// 目标：已有同主键旧行 + 一条源中没有的行（upsert 不应删除目标独有行）
	if _, err := e.InsertRow(ctx, cfg, scratch, "sync_dst", []string{"id", "name", "amount"}, []any{float64(2), "stale", float64(999.5)}); err != nil {
		t.Fatalf("dst stale: %v", err)
	}
	if _, err := e.InsertRow(ctx, cfg, scratch, "sync_dst", []string{"id", "name", "amount"}, []any{float64(99), "keep", float64(1)}); err != nil {
		t.Fatalf("dst keep: %v", err)
	}
	baseSync := func() *SyncDataReq {
		return &SyncDataReq{Source: tableRef("sync_src"), Target: tableRef("sync_dst"), Mode: "upsert", KeyColumns: nil}
	}
	dry := baseSync()
	dry.DryRun = true
	dryRes, err := e.SyncData(ctx, cfg, dry)
	if err != nil {
		t.Fatalf("SyncData dryRun: %v", err)
	}
	if dryRes.Read != 3 || dryRes.Applied != 3 || dryRes.Failed != 0 || len(dryRes.Preview) == 0 || len(dryRes.Errors) != 0 {
		t.Fatalf("dryRun result = %+v", dryRes)
	}
	if !strings.Contains(strings.Join(dryRes.Preview, "\n"), "ALTER TABLE") || !strings.Contains(strings.Join(dryRes.Preview, "\n"), "INSERT INTO") {
		t.Errorf("dryRun preview should show delete+insert phases: %v", dryRes.Preview)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT count(), countIf(name = 'stale'), countIf(name = 'keep') FROM `"+scratch+"`.`sync_dst`"); rows[0][0] != "2" || rows[0][1] != "1" || rows[0][2] != "1" {
		t.Fatalf("dryRun must not write target: %v", rows)
	}

	realReq := baseSync()
	realRes, err := e.SyncData(ctx, cfg, realReq)
	if err != nil {
		t.Fatalf("SyncData: %v", err)
	}
	if realRes.Read != 3 || realRes.Applied != 3 || realRes.Failed != 0 || len(realRes.Errors) != 0 || len(realRes.KeyColumn) != 1 || realRes.KeyColumn[0] != "id" {
		t.Fatalf("sync result = %+v", realRes)
	}
	got := chQueryStrings(t, e, ctx, cfg, "SELECT id, name, amount FROM `"+scratch+"`.`sync_dst` ORDER BY id")
	wantRows := [][]string{
		{"1", "alice", "1.25"},
		{"2", "<nil>", "<nil>"},
		{"3", "c\\d'e", "<nil>"},
		{"99", "keep", "1"},
	}
	if fmt.Sprint(got) != fmt.Sprint(wantRows) {
		t.Fatalf("synced dst rows:\n got  %v\n want %v", got, wantRows)
	}
	// 再同步一次：幂等（旧行被删除后重插，不产生重复行）
	again, err := e.SyncData(ctx, cfg, baseSync())
	if err != nil || again.Read != 3 || again.Applied != 3 || again.Failed != 0 {
		t.Fatalf("second sync = %+v, %v", again, err)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT count() FROM `"+scratch+"`.`sync_dst`"); rows[0][0] != "4" {
		t.Fatalf("idempotent sync count = %v", rows)
	}
	// insert 模式只追加，不走删除阶段
	if _, err := e.Exec(ctx, cfg, "TRUNCATE TABLE `"+scratch+"`.`sync_dst`"); err != nil {
		t.Fatalf("truncate dst: %v", err)
	}
	insReq := baseSync()
	insReq.Mode = "insert"
	insReq.BatchSize = 2
	insRes, err := e.SyncData(ctx, cfg, insReq)
	if err != nil || insRes.Read != 3 || insRes.Applied != 3 || insRes.Failed != 0 {
		t.Fatalf("insert-mode sync = %+v, %v", insRes, err)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT id, name FROM `"+scratch+"`.`sync_dst` ORDER BY id"); fmt.Sprint(rows) != "[[1 alice] [2 <nil>] [3 c\\d'e]]" {
		t.Fatalf("insert-mode rows = %v", rows)
	}
	// 同步键列不在同名字段中：应报错
	badKey := baseSync()
	badKey.KeyColumns = []string{"nope"}
	if _, err := e.SyncData(ctx, cfg, badKey); err == nil {
		t.Error("sync with unknown key column should error")
	}

	// ---- 6. 复制表（含数据）与重命名 ----
	dupRes, err := e.DuplicateTable(ctx, cfg, scratch, "t", "t_copy", true, scratch)
	if err != nil {
		t.Fatalf("DuplicateTable: %v", err)
	}
	if len(dupRes.Statements) != 2 || dupRes.Statements[0] != "CREATE TABLE `"+scratch+"`.`t_copy` AS `"+scratch+"`.`t`" {
		t.Errorf("duplicate statements = %v", dupRes.Statements)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT count() FROM `"+scratch+"`.`t_copy`"); rows[0][0] != "3" {
		t.Fatalf("copied row count = %v", rows)
	}
	if _, err := e.RenameTable(ctx, cfg, scratch, "t_copy", "t_renamed", scratch); err != nil {
		t.Fatalf("RenameTable: %v", err)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT count() FROM `"+scratch+"`.`t_renamed`"); rows[0][0] != "3" {
		t.Fatalf("renamed row count = %v", rows)
	}
	if _, err := e.Query(ctx, cfg, "SELECT count() FROM `"+scratch+"`.`t_copy`", 10); err == nil {
		t.Error("old table name should no longer exist after rename")
	}

	// 仅结构复制（不搬数据）
	if _, err := e.DuplicateTable(ctx, cfg, scratch, "t", "t_empty", false, scratch); err != nil {
		t.Fatalf("DuplicateTable empty: %v", err)
	}
	if rows := chQueryStrings(t, e, ctx, cfg, "SELECT count() FROM `"+scratch+"`.`t_empty`"); rows[0][0] != "0" {
		t.Fatalf("structure-only copy should be empty, got %v", rows)
	}

	// ---- 7. Query / session USE 切库 / Stats / 流式检索入口 ----
	rs, err := e.Query(ctx, cfg, "SELECT id, name FROM t ORDER BY id", 10, scratch)
	if err != nil {
		t.Fatalf("Query with database arg: %v", err)
	}
	if len(rs.Rows) != 3 || len(rs.Columns) != 2 || rs.Columns[0].Name != "id" {
		t.Fatalf("Query result = %+v", rs)
	}
	if _, err := e.Exec(ctx, cfg, "ALTER TABLE t MODIFY COMMENT 'session comment'", scratch); err != nil {
		t.Fatalf("Exec with database arg: %v", err)
	}
	stats, err := e.Stats(ctx, cfg)
	if err != nil || stats.Version == "" || stats.MaxConnections == nil || len(stats.Databases) == 0 {
		t.Fatalf("Stats = %+v, %v", stats, err)
	}
	foundScratch := false
	for _, ds := range stats.Databases {
		if ds.Name == scratch {
			foundScratch = true
			if ds.Tables != 6 {
				t.Logf("scratch %s tables=%d data=%d", scratch, ds.Tables, ds.DataSize)
			}
		}
	}
	if !foundScratch {
		t.Errorf("Stats.Databases missing %s: %+v", scratch, stats.Databases)
	}
}

func TestAlignColumnsHiddenAliasColumns(t *testing.T) {
	meta := []dialect.ColumnMeta{
		{Name: "event", RawType: "String", Comment: "事件"},
		{Name: "value", RawType: "UInt64"},
		{Name: "description", RawType: "String"},
		{Name: "name", RawType: "String", Default: "event"}, // ALIAS 列，SELECT * 不返回
	}
	got := alignColumns([]string{"event", "value", "description"}, meta)
	if len(got) != 3 {
		t.Fatalf("alignColumns len = %d, want 3: %+v", len(got), got)
	}
	if got[0].Name != "event" || got[0].RawType != "String" || got[0].Comment != "事件" || got[1].Name != "value" || got[2].Name != "description" {
		t.Errorf("alignColumns = %+v", got)
	}
	// 结果集里有元数据缺失的列：保留占位列，仍与结果列一一对应
	got = alignColumns([]string{"value", "extra"}, meta)
	if len(got) != 2 || got[0].Name != "value" || got[1].Name != "extra" || got[1].RawType != "" {
		t.Errorf("alignColumns with missing meta = %+v", got)
	}
}

// TestClickHousePageTableSystemColumns 回归：system 库里的表带有 ALIAS 列，
// SELECT * 的列数比 system.columns 元数据少，PageTable 不能因此 Scan 失败。
func TestClickHousePageTableSystemColumns(t *testing.T) {
	cfg := chExecConfig(t)
	e := NewExecutor(nil)
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	for _, table := range []string{"columns", "events", "clusters", "databases"} {
		page, err := e.PageTable(ctx, cfg, "system", table, 0, 5, nil)
		if err != nil {
			t.Fatalf("PageTable(system.%s): %v", table, err)
		}
		if len(page.Columns) == 0 {
			t.Fatalf("PageTable(system.%s): empty columns", table)
		}
		for i, row := range page.Rows {
			if len(row) != len(page.Columns) {
				t.Fatalf("PageTable(system.%s) row %d: %d values for %d columns", table, i, len(row), len(page.Columns))
			}
		}
		t.Logf("system.%s: columns=%d rows=%d total=%d", table, len(page.Columns), len(page.Rows), page.Total)
	}
}

func TestClickHouseNormalizeTimeValue(t *testing.T) {
	meta := map[string]dialect.ColumnMeta{
		"dt":   {Name: "dt", RawType: "DateTime"},
		"ndt":  {Name: "ndt", RawType: "Nullable(DateTime)"},
		"dt64": {Name: "dt64", RawType: "DateTime64(3)"},
		"d":    {Name: "d", RawType: "Date"},
		"s":    {Name: "s", RawType: "String"},
	}
	cases := []struct {
		col, in, want string
	}{
		{"dt", "2026-12-21T13:54:10+08:00", "2026-12-21 13:54:10"},
		{"dt", "2026-01-02 03:04:05", "2026-01-02 03:04:05"},
		{"ndt", "2026-12-21T13:54:10+08:00", "2026-12-21 13:54:10"},
		{"dt64", "2026-12-21T13:54:10.123+08:00", "2026-12-21 13:54:10.123"},
		{"d", "2026-12-21T13:54:10+08:00", "2026-12-21"},
		{"s", "2026-12-21T13:54:10+08:00", "2026-12-21T13:54:10+08:00"},
	}
	for _, tc := range cases {
		got := chNormalizeTimeValue(meta, tc.col, tc.in)
		if got != tc.want {
			t.Errorf("chNormalizeTimeValue(%s, %q) = %v, want %q", tc.col, tc.in, got, tc.want)
		}
	}
}

// ColumnMetaAlias 测试内投影，避免与 dialect 类型字段变化耦合。
type ColumnMetaAlias struct {
	Name       string
	RawType    string
	Nullable   bool
	PrimaryKey bool
	Default    string
	Comment    string
}
