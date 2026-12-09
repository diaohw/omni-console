# -*- coding: utf-8 -*-
"""B：后端生成「重命名表」「复制表」SQL。"""
import io

# ---------- 1) sqlexec/ddl.go ----------
P1 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.rstrip() + '''

// BuildRenameStatements 生成重命名表的 SQL。
func BuildRenameStatements(typ conn.ConnType, schema, table, newName string) ([]string, error) {
	if err := checkIdent("表名", table); err != nil {
		return nil, err
	}
	if err := checkIdent("新表名", newName); err != nil {
		return nil, err
	}
	old := qualify(typ, schema, table)
	nw := qualify(typ, schema, newName)
	if typ == conn.TypeMySQL {
		return []string{fmt.Sprintf("RENAME TABLE %s TO %s", old, nw)}, nil
	}
	return []string{fmt.Sprintf("ALTER TABLE %s RENAME TO %s", old, quote(typ, newName))}, nil
}

// BuildDuplicateStatements 生成复制表（结构 + 可选数据）的 SQL。
// MySQL 用 CREATE TABLE ... LIKE；PG 用 CREATE TABLE ... (LIKE ... INCLUDING ALL)。
func BuildDuplicateStatements(typ conn.ConnType, schema, table, newName string, withData bool) ([]string, error) {
	if err := checkIdent("表名", table); err != nil {
		return nil, err
	}
	if err := checkIdent("新表名", newName); err != nil {
		return nil, err
	}
	old := qualify(typ, schema, table)
	nw := qualify(typ, schema, newName)

	var out []string
	if typ == conn.TypeMySQL {
		out = append(out, fmt.Sprintf("CREATE TABLE %s LIKE %s", nw, old))
	} else {
		out = append(out, fmt.Sprintf("CREATE TABLE %s (LIKE %s INCLUDING ALL)", nw, old))
	}
	if withData {
		out = append(out, fmt.Sprintf("INSERT INTO %s SELECT * FROM %s", nw, old))
	}
	return out, nil
}
'''
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- 2) sqlexec/executor.go ----------
P2 = r"E:\Workspace\omni-console\engine\internal\sqlexec\executor.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    "// AlterTable 由结构化变更生成 SQL 并逐条执行。",
    '''// RenameTable 重命名表（SQL 由后端按方言生成）。
func (e *Executor) RenameTable(ctx context.Context, cfg *conn.ConnConfig, schema, table, newName, database string) (*AlterResult, error) {
	stmts, err := BuildRenameStatements(cfg.Type, schema, table, newName)
	if err != nil {
		return nil, err
	}
	return e.runStatements(ctx, cfg, stmts, database)
}

// DuplicateTable 复制表结构与数据。
func (e *Executor) DuplicateTable(ctx context.Context, cfg *conn.ConnConfig, schema, table, newName string, withData bool, database string) (*AlterResult, error) {
	stmts, err := BuildDuplicateStatements(cfg.Type, schema, table, newName, withData)
	if err != nil {
		return nil, err
	}
	return e.runStatements(ctx, cfg, stmts, database)
}

// runStatements 逐条执行并累计影响行数。
func (e *Executor) runStatements(ctx context.Context, cfg *conn.ConnConfig, stmts []string, database string) (*AlterResult, error) {
	var total int64
	for _, s := range stmts {
		r, err := e.Exec(ctx, cfg, s, database)
		if err != nil {
			return &AlterResult{Statements: stmts, Affected: total},
				fmt.Errorf("执行失败（%s）：%w", s, err)
		}
		total += r.Affected
	}
	return &AlterResult{Statements: stmts, Affected: total}, nil
}

// AlterTable 由结构化变更生成 SQL 并逐条执行。''',
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
