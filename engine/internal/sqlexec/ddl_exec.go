package sqlexec

import (
	"context"
	"fmt"

	"omni-console/engine/internal/conn"
)

// AlterResult 执行结果。
type AlterResult struct {
	Statements []string `json:"statements"`
	Affected   int64    `json:"affected"`
}

// RenameTable 重命名表（SQL 由后端按方言生成）。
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

// AlterTable 由结构化变更生成 SQL 并逐条执行。
// 前端只需提交 TableAlterReq，SQL 完全由后端按方言生成。
func (e *Executor) AlterTable(ctx context.Context, cfg *conn.ConnConfig, req *TableAlterReq, database string) (*AlterResult, error) {
	stmts, err := BuildAlterStatements(cfg.Type, req)
	if err != nil {
		return nil, err
	}
	if len(stmts) == 0 {
		return &AlterResult{Statements: []string{}}, nil
	}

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
