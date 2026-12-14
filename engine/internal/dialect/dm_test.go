package dialect

import (
	"testing"

	"omni-console/engine/internal/conn"
)

// TestDMDialectIdentQuoting 达梦用双引号引用标识符，不能用反引号。
func TestDMDialectIdentQuoting(t *testing.T) {
	d := DMDialect{}
	if got := d.EscapeIdent("T_USER"); got != `"T_USER"` {
		t.Fatalf("EscapeIdent = %s", got)
	}
}

// TestDMDialectPaginate 达梦支持 LIMIT n OFFSET m。
func TestDMDialectPaginate(t *testing.T) {
	d := DMDialect{}
	got := d.Paginate("SELECT 1 FROM DUAL", 20, 10)
	want := "SELECT 1 FROM DUAL LIMIT 10 OFFSET 20"
	if got != want {
		t.Fatalf("Paginate = %q, want %q", got, want)
	}
}

// TestDMTypeExpr 由元数据还原类型表达式，长度/精度不能丢。
func TestDMTypeExpr(t *testing.T) {
	cases := []struct {
		in   ColumnMeta
		want string
	}{
		{ColumnMeta{DataType: "VARCHAR", Length: 64}, "VARCHAR(64)"},
		{ColumnMeta{DataType: "varchar2", Length: 32}, "VARCHAR2(32)"},
		{ColumnMeta{DataType: "DECIMAL", Length: 12, Scale: 2}, "DECIMAL(12,2)"},
		{ColumnMeta{DataType: "INT"}, "INT"},
		{ColumnMeta{DataType: "TIMESTAMP", Scale: 6}, "TIMESTAMP(6)"},
		{ColumnMeta{DataType: "CLOB"}, "CLOB"},
	}
	for _, c := range cases {
		if got := dmTypeExpr(c.in); got != c.want {
			t.Errorf("dmTypeExpr(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestDMOpenDBNotConnecting sql.Open 是惰性的：只校验 DSN 能被驱动解析，
// 不会真的建 TCP 连接，所以没有实例也能跑。
func TestDMOpenDBNotConnecting(t *testing.T) {
	db, err := DMDialect{}.Open(&conn.ConnConfig{
		Type: conn.TypeDM, Host: "127.0.0.1", Port: 5236,
		User: "SYSDBA", Password: "SYSDBA001", Schema: "OMNI",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
}
