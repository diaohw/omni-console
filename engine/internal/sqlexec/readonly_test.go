package sqlexec

import (
	"testing"

	"omni-console/engine/internal/conn"
)

// TestReadOnlySessionStmt 只读连接必须在数据库侧也强制只读：
// PostgreSQL/MySQL 有可靠的会话级只读开关，达梦/ClickHouse 没有，
// 这时返回空串（由调用方回落到普通会话 + 策略层兜底）。
func TestReadOnlySessionStmt(t *testing.T) {
	if stmt := readOnlySessionStmt(conn.TypePostgres); stmt == "" {
		t.Fatal("PostgreSQL 应有会话级只读语句")
	} else if stmt != "SET default_transaction_read_only = on" {
		t.Fatalf("PostgreSQL 只读语句不对: %s", stmt)
	}
	if stmt := readOnlySessionStmt(conn.TypeMySQL); stmt == "" {
		t.Fatal("MySQL 应有会话级只读语句")
	} else if stmt != "SET SESSION TRANSACTION READ ONLY" {
		t.Fatalf("MySQL 只读语句不对: %s", stmt)
	}
	for _, typ := range []conn.ConnType{conn.TypeClickHouse, conn.TypeDM} {
		if stmt := readOnlySessionStmt(typ); stmt != "" {
			t.Fatalf("%s 不应声明会话级只读（无可靠语义），实际 %q", typ, stmt)
		}
	}
}

// TestWritableSessionStmt 解锁后必须能把会话改回可写：
// 只读是会话级状态，池里的连接可能还带着上一次只读会话的标记。
func TestWritableSessionStmt(t *testing.T) {
	if stmt := writableSessionStmt(conn.TypePostgres); stmt != "SET default_transaction_read_only = off" {
		t.Fatalf("PostgreSQL 可写语句不对: %q", stmt)
	}
	if stmt := writableSessionStmt(conn.TypeMySQL); stmt != "SET SESSION TRANSACTION READ WRITE" {
		t.Fatalf("MySQL 可写语句不对: %q", stmt)
	}
	// 只读/可写必须成对：能设只读的方言，必须也能复位
	for _, typ := range []conn.ConnType{conn.TypePostgres, conn.TypeMySQL, conn.TypeDM, conn.TypeClickHouse} {
		if readOnlySessionStmt(typ) != "" && writableSessionStmt(typ) == "" {
			t.Fatalf("%s 能设只读却没有复位语句，归还池后会污染后续会话", typ)
		}
	}
}
