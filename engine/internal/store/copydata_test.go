package store

import (
	"context"
	"path/filepath"
	"testing"
)

// seedMetaDB 往元数据库里灌一组能覆盖各业务表的数据。
func seedMetaDB(t *testing.T, st *SQLStore) {
	t.Helper()
	stmts := []string{
		`INSERT INTO connection_group (id, parent_id, name, sort_order, created_at, updated_at)
		 VALUES ('g_demo', '', '演示分组', 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO connection (id, name, category, type, host, port, user, password_enc, database,
		     group_id, group_name, tags_json, extra_json, ssh_host, ssh_port, ssh_user, ssh_pass,
		     ssl_json, read_only, created_at, updated_at)
		 VALUES ('c_mysql', '本地 MySQL', 'database', 'mysql', '127.0.0.1', 3306, 'root', 'enc',
		     'demo', 'g_demo', '演示分组', '[]', '{}', '', 0, '', '', '{}', 0,
		     '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
		        ('c_redis', '本地 Redis', 'middleware', 'redis', '127.0.0.1', 6379, '', 'enc',
		     '', 'g_demo', '演示分组', '["测试"]', '{}', '', 0, '', '', '{}', 1,
		     '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO db_connection (connection_id, db_type, host, port, user, password_enc, database,
		     remember_password, ssl_json, http_json, advanced_json, created_at, updated_at)
		 VALUES ('c_mysql', 'mysql', '127.0.0.1', 3306, 'root', 'enc', 'demo', 1, '{}', '{}', '{}',
		     '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO er_layout (conn_id, schema_name, layout_json, updated_at)
		 VALUES ('c_mysql', 'demo', '{"scale":1}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO user (id, username, password_hash, role, is_owner, created_at)
		 VALUES ('u_admin', 'admin', 'hash-a', 'admin', 1, 1767225600),
		        ('u_bob', 'bob', 'hash-b', 'user', 0, 1767225700)`,
		`INSERT INTO user_pref (user_id, key, value, updated_at)
		 VALUES ('admin', 'theme.mode', '"dark"', 1767225600)`,
		`INSERT INTO audit (time, user, action, detail)
		 VALUES (1767225600, 'admin', 'login', 'admin'),
		        (1767225700, 'bob', 'login_failed', 'bob')`,
		`INSERT INTO ddl_history (ts, user, conn_id, conn_name, database_name, schema_name, table_name,
		     action, db_type, before_json, after_json, statements, result, duration_ms)
		 VALUES (1767225600, 'admin', 'c_mysql', '本地 MySQL', 'demo', 'demo', 't1',
		     'alter', 'mysql', '{}', '{}', 'ALTER TABLE t1 ADD COLUMN a INT', 'ok', 12)`,
		// session / safety_token 不应被迁移
		`INSERT INTO session (token, username, created_at, expires_at, last_seen)
		 VALUES ('tok-1', 'admin', 1767225600, 1769800000, 1767225600)`,
		`INSERT INTO safety_token (kind, token, conn_id, action, fingerprint, risk, reason, expires_at)
		 VALUES ('unlock', 'unlock-1', 'c_mysql', '', '', '', '', 1769800000)`,
	}
	for _, q := range stmts {
		if _, err := st.Exec(q); err != nil {
			t.Fatalf("灌数据失败: %v\nSQL: %s", err, q)
		}
	}
}

func TestCopyBusinessDataOverwrite(t *testing.T) {
	dir := t.TempDir()
	src, err := OpenSQLite(filepath.Join(dir, "src.db"))
	if err != nil {
		t.Fatalf("open src: %v", err)
	}
	defer src.Close()
	dst, err := OpenSQLite(filepath.Join(dir, "dst.db"))
	if err != nil {
		t.Fatalf("open dst: %v", err)
	}
	defer dst.Close()
	seedMetaDB(t, src)

	stats, err := InspectBusinessTables(context.Background(), dst)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if HasBusinessData(stats) {
		t.Fatal("新库不应有业务数据")
	}

	rep, err := CopyBusinessData(context.Background(), dst, src, CopyModeOverwrite)
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	if rep.Total == 0 {
		t.Fatal("迁移行数不应为 0")
	}
	// 业务表行数应一致
	for _, table := range []string{"connection", "connection_group", "db_connection", "er_layout", "user", "user_pref", "audit", "ddl_history"} {
		want, err := countRows(context.Background(), src, table)
		if err != nil {
			t.Fatalf("count src %s: %v", table, err)
		}
		got, err := countRows(context.Background(), dst, table)
		if err != nil {
			t.Fatalf("count dst %s: %v", table, err)
		}
		if want != got {
			t.Fatalf("表 %s 行数不一致: src=%d dst=%d", table, want, got)
		}
	}
	// 短期凭证不迁移
	if n, _ := countRows(context.Background(), dst, "session"); n != 0 {
		t.Fatalf("session 不应被迁移，实际 %d 行", n)
	}
	if n, _ := countRows(context.Background(), dst, "safety_token"); n != 0 {
		t.Fatalf("safety_token 不应被迁移，实际 %d 行", n)
	}
	// 初始账户标记要跟着走，否则切换后 owner 保护会失效
	u, err := dst.GetUser("admin")
	if err != nil || u == nil {
		t.Fatalf("读取迁移后的 admin 失败: %v", err)
	}
	if !u.IsOwner || u.Role != "admin" {
		t.Fatalf("owner 标记丢失: %+v", u)
	}
}

func TestCopyBusinessDataSkipKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	src, err := OpenSQLite(filepath.Join(dir, "src.db"))
	if err != nil {
		t.Fatalf("open src: %v", err)
	}
	defer src.Close()
	dst, err := OpenSQLite(filepath.Join(dir, "dst.db"))
	if err != nil {
		t.Fatalf("open dst: %v", err)
	}
	defer dst.Close()
	seedMetaDB(t, src)

	// 目标库先放一条自己的连接
	if _, err := dst.Exec(`INSERT INTO connection (id, name, category, type, host, port, user,
	    password_enc, database, group_id, group_name, tags_json, extra_json, ssh_host, ssh_port,
	    ssh_user, ssh_pass, ssl_json, read_only, created_at, updated_at)
	    VALUES ('c_keep', '目标库自己的连接', 'database', 'postgresql', '10.0.0.1', 5432, 'u', '',
	    'db', '', '', '[]', '{}', '', 0, '', '', '{}', 0, '2026-01-02T00:00:00Z', '2026-01-02T00:00:00Z')`); err != nil {
		t.Fatalf("准备目标库数据失败: %v", err)
	}

	rep, err := CopyBusinessData(context.Background(), dst, src, CopyModeSkip)
	if err != nil {
		t.Fatalf("copy skip: %v", err)
	}
	var connStat *TableStat
	for i := range rep.Tables {
		if rep.Tables[i].Table == "connection" {
			connStat = &rep.Tables[i]
		}
	}
	if connStat == nil || !connStat.Skipped {
		t.Fatalf("connection 表应按 skip 策略保留，实际 %+v", connStat)
	}
	if n, _ := countRows(context.Background(), dst, "connection"); n != 1 {
		t.Fatalf("目标库 connection 应保持 1 行，实际 %d", n)
	}
	if _, err := dst.GetConnection("c_keep"); err != nil {
		t.Fatalf("目标库原有连接应保留: %v", err)
	}
	if _, err := dst.GetConnection("c_mysql"); err == nil {
		t.Fatal("skip 策略不应把源库连接写进非空表")
	}
	// 空表（如 user）仍会被迁移
	if u, err := dst.GetUser("bob"); err != nil || u == nil {
		t.Fatalf("空表应按 skip 策略正常迁移，bob 未找到: %v", err)
	}
}

func TestCopyBusinessDataSkipsNothingWhenTargetEmpty(t *testing.T) {
	dir := t.TempDir()
	src, _ := OpenSQLite(filepath.Join(dir, "src.db"))
	defer src.Close()
	dst, _ := OpenSQLite(filepath.Join(dir, "dst.db"))
	defer dst.Close()
	seedMetaDB(t, src)

	// 目标库为空时，skip 策略等价于全量迁移
	rep, err := CopyBusinessData(context.Background(), dst, src, CopyModeSkip)
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	for _, s := range rep.Tables {
		if s.Skipped {
			t.Fatalf("空目标库不应跳过任何表: %+v", s)
		}
	}
	if n, _ := countRows(context.Background(), dst, "connection"); n != 2 {
		t.Fatalf("connection 应迁移 2 行，实际 %d", n)
	}
}