package policy

import "testing"

// TestSideEffectFunctionIsNotReadOnly 覆盖「只读连接绕过写网关」这一类缺陷：
// 语句以 SELECT 开头，但调用的内置函数会改服务端状态，必须判为写操作。
func TestSideEffectFunctionIsNotReadOnly(t *testing.T) {
	write := []string{
		"SELECT setval('s', 1, true)",
		"select setval('s', (select max(id) from t))",
		"SELECT nextval('s')",
		"SELECT pg_terminate_backend(123)",
		"SELECT pg_cancel_backend(123)",
		"SELECT pg_reload_conf()",
		"SELECT pg_switch_wal()",
		"SELECT pg_create_restore_point('x')",
		"SELECT lo_import('/etc/passwd')",
		"SELECT lo_export(1, '/tmp/a')",
		"SELECT lo_unlink(1)",
		"SELECT dblink_exec('c', 'delete from t')",
		"SELECT pg_read_file('/etc/passwd')",
		"SELECT pg_ls_dir('.')",
		"WITH x AS (SELECT 1) SELECT setval('s', 2)",
		"/* c */ SELECT\n  setval('s',3)",
	}
	for _, sql := range write {
		a := Analyze(sql, "postgresql")
		if a.ReadOnly {
			t.Fatalf("%q 应判为写操作，实际 readOnly=true", sql)
		}
		if a.Risk != RiskHigh {
			t.Fatalf("%q 风险应为 high，实际 %s", sql, a.Risk)
		}
		if a.Reason == "" {
			t.Fatalf("%q 应给出拒绝原因", sql)
		}
	}
}

// TestSideEffectNameInLiteralStaysReadOnly 确认字符串字面量/列名里出现这些词不会误判。
func TestSideEffectNameInLiteralStaysReadOnly(t *testing.T) {
	read := []string{
		"SELECT 'setval' AS note",
		"SELECT 'select setval(1)' AS note",
		"SELECT id, name FROM t WHERE note = 'nextval'",
		"SELECT count(*) FROM t",
		"SELECT now(), current_user",
		"SELECT last_value FROM s",
	}
	for _, sql := range read {
		if a := Analyze(sql, "postgresql"); !a.ReadOnly {
			t.Fatalf("%q 应判为只读，实际 reason=%s", sql, a.Reason)
		}
	}
}

// TestSideEffectMySQL 确认 MySQL 方言同一套规则生效。
func TestSideEffectMySQL(t *testing.T) {
	if a := Analyze("SELECT setval('s',1)", "mysql"); a.ReadOnly {
		t.Fatal("MySQL 下 SELECT setval() 也应判为写操作")
	}
	if a := Analyze("SELECT * FROM t FOR UPDATE", "mysql"); a.ReadOnly {
		t.Fatal("SELECT ... FOR UPDATE 应判为写操作")
	}
}
