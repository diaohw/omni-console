# -*- coding: utf-8 -*-
"""把 RenameTable / DuplicateTable / runStatements 放进 ddl.go（Executor 方法）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

if "func (e *Executor) RenameTable" in s:
    print("already exists")
else:
    s = s.replace(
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
	for _, st := range stmts {
		r, err := e.Exec(ctx, cfg, st, database)
		if err != nil {
			return &AlterResult{Statements: stmts, Affected: total},
				fmt.Errorf("执行失败（%s）：%w", st, err)
		}
		total += r.Affected
	}
	return &AlterResult{Statements: stmts, Affected: total}, nil
}

// AlterTable 由结构化变更生成 SQL 并逐条执行。''',
        1,
    )
    io.open(P, "w", encoding="utf-8").write(s)
    print("inserted")

print("ok")
