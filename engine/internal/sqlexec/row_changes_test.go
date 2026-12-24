package sqlexec

import (
	"strings"
	"testing"

	"omni-console/engine/internal/conn"
)

func TestPreviewRowChangesPostgres(t *testing.T) {
	e := &Executor{}
	cfg := &conn.ConnConfig{Type: conn.TypePostgres}
	preview, err := e.PreviewRowChanges(cfg, "public", "users", []RowChange{
		{Kind: "insert", Columns: []string{"name", "age"}, Values: []any{"O'Reilly", 30}},
		{Kind: "update", Set: map[string]any{"name": "new"}, Defaults: []string{"age"}, Where: map[string]any{"id": 7}},
		{Kind: "delete", Where: map[string]any{"id": 8, "deleted_at": nil}},
	})
	if err != nil {
		t.Fatalf("PreviewRowChanges: %v", err)
	}
	if !preview.Transactional {
		t.Fatalf("PostgreSQL should be transactional")
	}
	if preview.Summary != "1 条新增、1 条更新、1 条删除" {
		t.Fatalf("summary = %q", preview.Summary)
	}
	if len(preview.Statements) != 3 {
		t.Fatalf("statements = %d", len(preview.Statements))
	}
	wantInsert := `INSERT INTO "public"."users" ("name", "age") VALUES ('O''Reilly', 30)`
	if preview.Statements[0].SQL != wantInsert {
		t.Fatalf("insert SQL = %q, want %q", preview.Statements[0].SQL, wantInsert)
	}
	wantUpdate := `UPDATE "public"."users" SET "age"=DEFAULT, "name"='new' WHERE "id"=7`
	if preview.Statements[1].SQL != wantUpdate {
		t.Fatalf("update SQL = %q, want %q", preview.Statements[1].SQL, wantUpdate)
	}
	wantDelete := `DELETE FROM "public"."users" WHERE "deleted_at" IS NULL AND "id"=8`
	if preview.Statements[2].SQL != wantDelete {
		t.Fatalf("delete SQL = %q, want %q", preview.Statements[2].SQL, wantDelete)
	}
}

func TestPreviewRowChangesMySQLAndDM(t *testing.T) {
	e := &Executor{}
	mysqlPreview, err := e.PreviewRowChanges(&conn.ConnConfig{Type: conn.TypeMySQL}, "app", "t", []RowChange{
		{Kind: "insert", Columns: []string{"name"}, Values: []any{`a\b`}},
		{Kind: "update", Set: map[string]any{"v": nil}, Where: map[string]any{"id": 1}},
	})
	if err != nil {
		t.Fatalf("MySQL preview: %v", err)
	}
	if got := mysqlPreview.Statements[0].SQL; got != "INSERT INTO `app`.`t` (`name`) VALUES ('a\\\\b')" {
		t.Fatalf("mysql insert = %q", got)
	}
	if got := mysqlPreview.Statements[1].SQL; got != "UPDATE `app`.`t` SET `v`=NULL WHERE `id`=1" {
		t.Fatalf("mysql update = %q", got)
	}
	if mysqlPreview.Counts["insert"] != 1 || mysqlPreview.Counts["update"] != 1 || mysqlPreview.Counts["delete"] != 0 {
		t.Fatalf("counts = %+v", mysqlPreview.Counts)
	}

	dmPreview, err := e.PreviewRowChanges(&conn.ConnConfig{Type: conn.TypeDM}, "OMNI", "T", []RowChange{
		{Kind: "delete", Where: map[string]any{"ID": 1}},
	})
	if err != nil {
		t.Fatalf("DM preview: %v", err)
	}
	if got := dmPreview.Statements[0].SQL; got != `DELETE FROM "OMNI"."T" WHERE "ID"=1` {
		t.Fatalf("dm delete = %q", got)
	}
}

func TestPreviewRowChangesClickHouse(t *testing.T) {
	e := &Executor{}
	cfg := &conn.ConnConfig{Type: conn.TypeClickHouse}
	preview, err := e.PreviewRowChanges(cfg, "omni", "events", []RowChange{
		{Kind: "update", Set: map[string]any{"name": "x"}, Where: map[string]any{"id": 1, "deleted": nil}},
		{Kind: "delete", Where: map[string]any{"id": 2}},
	})
	if err != nil {
		t.Fatalf("ClickHouse preview: %v", err)
	}
	if preview.Transactional {
		t.Fatalf("ClickHouse should not be transactional")
	}
	if got := preview.Statements[0].SQL; !strings.Contains(got, "ALTER TABLE `omni`.`events` UPDATE") || !strings.HasSuffix(got, "SETTINGS mutations_sync = 1") {
		t.Fatalf("clickhouse update = %q", got)
	}
	if !strings.Contains(preview.Statements[0].SQL, "`deleted` IS NULL") {
		t.Fatalf("clickhouse null condition = %q", preview.Statements[0].SQL)
	}
	if got := preview.Statements[1].SQL; got != "ALTER TABLE `omni`.`events` DELETE WHERE `id` = 2 SETTINGS mutations_sync = 1" {
		t.Fatalf("clickhouse delete = %q", got)
	}

	if _, err := e.PreviewRowChanges(cfg, "omni", "events", []RowChange{
		{Kind: "update", Defaults: []string{"name"}, Where: map[string]any{"id": 1}},
	}); err == nil || !strings.Contains(err.Error(), "DEFAULT") {
		t.Fatalf("expected ClickHouse DEFAULT error, got %v", err)
	}
}

func TestPreviewRowChangesValidation(t *testing.T) {
	e := &Executor{}
	cfg := &conn.ConnConfig{Type: conn.TypePostgres}
	cases := []struct {
		name    string
		changes []RowChange
		want    string
	}{
		{"empty", nil, "没有待预览的变更"},
		{"missing table", []RowChange{{Kind: "delete", Where: map[string]any{"id": 1}}}, "缺少 table 参数"},
		{"bad kind", []RowChange{{Kind: "merge", Where: map[string]any{"id": 1}}}, "不支持的变更类型"},
		{"insert columns mismatch", []RowChange{{Kind: "insert", Columns: []string{"a"}, Values: []any{1, 2}}}, "列与值数量不一致"},
		{"insert duplicate col", []RowChange{{Kind: "insert", Columns: []string{"a", "a"}, Values: []any{1, 2}}}, "重复"},
		{"update no where", []RowChange{{Kind: "update", Set: map[string]any{"a": 1}}}, "缺少 WHERE"},
		{"update empty set", []RowChange{{Kind: "update", Where: map[string]any{"id": 1}}}, "没有要更新的字段"},
		{"update conflict defaults", []RowChange{{Kind: "update", Set: map[string]any{"a": 1}, Defaults: []string{"a"}, Where: map[string]any{"id": 1}}}, "同时出现在"},
		{"delete no where", []RowChange{{Kind: "delete"}}, "缺少 WHERE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table := "t"
			if tc.name == "missing table" {
				table = " "
			}
			_, err := e.PreviewRowChanges(cfg, "public", table, tc.changes)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want contains %q", err, tc.want)
			}
		})
	}
}
