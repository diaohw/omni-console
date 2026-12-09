package sqlexec

import (
	"context"
	"fmt"
	"strings"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// TableData 表数据分页结果。
type TableData struct {
	Columns []dialect.ColumnMeta `json:"columns"`
	Rows    [][]any              `json:"rows"`
	Total   int64                `json:"total"`
	Offset  int                  `json:"offset"`
	Limit   int                  `json:"limit"`
}

// PageTable 分页查询表数据（SELECT * 按 offset/limit，可选列过滤）。
// filters 为「列名 → 关键字」，全部以 AND 组合，用 LIKE '%v%' 匹配。
// rawWhere 为原始条件（WHERE 之后的部分），非空时替代 filters。
func (e *Executor) PageTable(ctx context.Context, cfg *conn.ConnConfig, schema, table string, offset, limit int, filters map[string]string, rawWhere ...string) (*TableData, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	qualified := qualify(d, schema, table)

	// 用户手写的 WHERE 条件：拒绝多语句，其余交给数据库解析
	customWhere := ""
	if len(rawWhere) > 0 {
		customWhere = strings.TrimSpace(rawWhere[0])
		customWhere = strings.TrimSuffix(customWhere, ";")
		if strings.Contains(customWhere, ";") {
			return nil, fmt.Errorf("筛选条件不能包含分号（不支持多语句）")
		}
	}

	cols, err := d.Columns(ctx, db, schema, table)
	if err != nil {
		return nil, err
	}

	// 组装 WHERE（列名白名单校验，值转义单引号）
	where := ""
	if len(filters) > 0 {
		valid := map[string]bool{}
		for _, c := range cols {
			valid[c.Name] = true
		}
		var conds []string
		for col, val := range filters {
			if val == "" || !valid[col] {
				continue
			}
			escaped := strings.ReplaceAll(val, "'", "''")
			conds = append(conds, d.EscapeIdent(col)+" LIKE '%"+escaped+"%'")
		}
		if len(conds) > 0 {
			where = " WHERE " + strings.Join(conds, " AND ")
		}
	}
	if customWhere != "" {
		where = " WHERE (" + customWhere + ")"
	}

	var total int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+qualified+where).Scan(&total); err != nil {
		return nil, err
	}

	query := d.Paginate("SELECT * FROM "+qualified+where, offset, limit)
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &TableData{
		Columns: cols,
		Rows:    [][]any{},
		Total:   total,
		Offset:  offset,
		Limit:   limit,
	}
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]any, len(cols))
		for i, v := range values {
			row[i] = normalize(v)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, rows.Err()
}

// UpdateRow 按 where 条件更新表数据。
func (e *Executor) UpdateRow(ctx context.Context, cfg *conn.ConnConfig, schema, table string, set, where map[string]any) (*ExecResult, error) {
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	return e.Exec(ctx, cfg, buildUpdate(d, qualify(d, schema, table), set, where))
}

// InsertRow 插入一行。
func (e *Executor) InsertRow(ctx context.Context, cfg *conn.ConnConfig, schema, table string, cols []string, values []any) (*ExecResult, error) {
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	return e.Exec(ctx, cfg, buildInsert(d, qualify(d, schema, table), cols, values))
}

// DeleteRow 按 where 条件删除数据。
func (e *Executor) DeleteRow(ctx context.Context, cfg *conn.ConnConfig, schema, table string, where map[string]any) (*ExecResult, error) {
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	return e.Exec(ctx, cfg, buildDelete(d, qualify(d, schema, table), where))
}

func qualify(d dialect.Dialect, schema, table string) string {
	if schema != "" {
		return d.EscapeIdent(schema) + "." + d.EscapeIdent(table)
	}
	return d.EscapeIdent(table)
}

func buildUpdate(d dialect.Dialect, table string, set, where map[string]any) string {
	var sets []string
	for k, v := range set {
		sets = append(sets, d.EscapeIdent(k)+"="+formatValue(v))
	}
	var conds []string
	for k, v := range where {
		conds = append(conds, d.EscapeIdent(k)+"="+formatValue(v))
	}
	return fmt.Sprintf("UPDATE %s SET %s WHERE %s", table, strings.Join(sets, ", "), strings.Join(conds, " AND "))
}

func buildInsert(d dialect.Dialect, table string, cols []string, values []any) string {
	var cs, vs []string
	for i, c := range cols {
		cs = append(cs, d.EscapeIdent(c))
		vs = append(vs, formatValue(values[i]))
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(cs, ", "), strings.Join(vs, ", "))
}

func buildDelete(d dialect.Dialect, table string, where map[string]any) string {
	var conds []string
	for k, v := range where {
		conds = append(conds, d.EscapeIdent(k)+"="+formatValue(v))
	}
	return fmt.Sprintf("DELETE FROM %s WHERE %s", table, strings.Join(conds, " AND "))
}

func formatValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "TRUE"
		}
		return "FALSE"
	case string:
		return "'" + strings.ReplaceAll(t, "'", "''") + "'"
	default:
		return fmt.Sprintf("%v", v)
	}
}
