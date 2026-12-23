package sqlexec

import (
	"strings"
	"testing"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

func TestMySQLStringLiteralEscapesBackslash(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"json quotes", `{"quote": "he said \"hi\""}`, `'{"quote": "he said \\"hi\\""}'`},
		{"windows path", `C:\tmp\x`, `'C:\\tmp\\x'`},
		{"quote doubled", "O'Brien", "'O''Brien'"},
		{"control chars", "a\nb\rc\td\x00e\x1a", `'a\nb\rc\td\0e\Z'`},
	}
	for _, tc := range cases {
		if got := mysqlStringLiteral(tc.in); got != tc.want {
			t.Errorf("%s: mysqlStringLiteral(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestBuildInsertUsesDialectEscaping(t *testing.T) {
	my, err := dialect.MustGet(conn.TypeMySQL)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := dialect.MustGet(conn.TypePostgres)
	if err != nil {
		t.Fatal(err)
	}
	const payload = `{"quote": "he said \"hi\""}`
	mySQL := buildInsert(my, "`t`", []string{"payload"}, []any{payload})
	if !strings.Contains(mySQL, `\\"hi\\"`) {
		t.Fatalf("MySQL insert did not escape backslashes: %s", mySQL)
	}
	// PostgreSQL 的 standard_conforming_strings 下反斜杠就是普通字符，保持原样。
	pgSQL := buildInsert(pg, `"t"`, []string{"payload"}, []any{payload})
	if !strings.Contains(pgSQL, `\"hi\"`) || strings.Contains(pgSQL, `\\"hi\\"`) {
		t.Fatalf("PostgreSQL insert should keep backslashes unchanged: %s", pgSQL)
	}
}
