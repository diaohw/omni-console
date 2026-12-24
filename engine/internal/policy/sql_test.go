package policy

import "testing"

func TestReadOnlyClassification(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		db   string
		want bool
	}{
		{"select", "SELECT 1", "mysql", true},
		{"select with comment", "-- note\n/* block */ SELECT * FROM t WHERE name = 'drop table x'", "postgresql", true},
		{"select semicolon string", "SELECT ';DROP TABLE t'", "mysql", true},
		{"show", "SHOW TABLES", "mysql", true},
		{"describe", "DESCRIBE t", "postgresql", true},
		{"explain", "EXPLAIN SELECT 1", "postgresql", true},
		{"explain analyze", "EXPLAIN ANALYZE SELECT 1", "postgresql", false},
		{"cte select", "WITH x AS (SELECT 1 AS n) SELECT * FROM x", "postgresql", true},
		{"cte insert", "WITH x AS (SELECT 1) INSERT INTO t SELECT * FROM x", "postgresql", false},
		{"cte delete", "WITH x AS (SELECT 1) DELETE FROM t WHERE id IN (SELECT * FROM x)", "postgresql", false},
		{"select into outfile", "SELECT * FROM t INTO OUTFILE '/tmp/x'", "mysql", false},
		{"select for update", "SELECT * FROM t WHERE id = 1 FOR UPDATE", "mysql", false},
		{"insert", "INSERT INTO t(a) VALUES(1)", "mysql", false},
		{"update with where", "UPDATE t SET a = 1 WHERE id = 2", "postgresql", false},
		{"comment before insert", "-- comment\nINSERT INTO t VALUES (1)", "mysql", false},
		{"multi select", "SELECT 1; SELECT 2", "postgresql", true},
		{"multi select + drop", "SELECT 1; DROP TABLE t", "mysql", false},
		{"empty", "   -- only comment\n", "mysql", false},
		{"dollar quoted", "SELECT $tag$ DROP TABLE t; $tag$", "postgresql", true},
		{"double quote identifier", `SELECT "update" FROM "delete"`, "postgresql", true},
		{"backtick identifier", "SELECT `update` FROM `delete`", "mysql", true},
		{"backslash string mysql", `SELECT 'a\'; DROP TABLE t` , "mysql", true},
		{"backslash string pg", `SELECT 'a\'; DROP TABLE t`, "postgresql", false},
		{"hash comment mysql", "# comment\nSELECT 1", "mysql", true},
		{"hash not comment clickhouse", "# comment\nSELECT 1", "clickhouse", false},
		{"alter update clickhouse", "ALTER TABLE t UPDATE a = 1 WHERE id = 2", "clickhouse", false},
		{"optimize", "OPTIMIZE TABLE t", "clickhouse", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := IsReadOnly(tc.sql, tc.db)
			if got != tc.want {
				t.Errorf("IsReadOnly(%q, %s) = %v, want %v (analysis=%+v)", tc.sql, tc.db, got, tc.want, Analyze(tc.sql, tc.db))
			}
		})
	}
}

func TestRiskAndKind(t *testing.T) {
	cases := []struct {
		sql      string
		wantKind string
		wantRisk string
	}{
		{"SELECT 1", KindRead, RiskLow},
		{"DELETE FROM t", KindDML, RiskHigh},
		{"DELETE FROM t WHERE id=1", KindDML, RiskMedium},
		{"UPDATE t SET a=1", KindDML, RiskHigh},
		{"UPDATE t SET a=1 WHERE id=1", KindDML, RiskMedium},
		{"DROP TABLE t", KindDDL, RiskHigh},
		{"CREATE TABLE t(a int)", KindDDL, RiskHigh},
		{"ALTER TABLE t ADD COLUMN a int", KindDDL, RiskHigh},
		{"ALTER TABLE t UPDATE a=1 WHERE id=1", KindDDL, RiskHigh},
		{"SELECT 1; DROP TABLE t", KindDDL, RiskHigh},
	}
	for _, tc := range cases {
		a := Analyze(tc.sql, "mysql")
		if a.Kind != tc.wantKind || a.Risk != tc.wantRisk {
			t.Errorf("Analyze(%q) kind=%s risk=%s, want kind=%s risk=%s (%+v)", tc.sql, a.Kind, a.Risk, tc.wantKind, tc.wantRisk, a)
		}
	}
	if !Analyze("CREATE TABLE t(a int); DROP TABLE t", "mysql").HasDDL {
		t.Error("HasDDL should be true")
	}
	if Analyze("DROP TABLE t", "mysql").ReadOnly {
		t.Error("DROP should not be readonly")
	}
}