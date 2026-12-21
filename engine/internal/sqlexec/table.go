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
	// 达梦这类「库≠模式」的方言：前端可能把库名当 schema 传下来，
	// 直接拼进 SQL 会报「无效的模式名」，这里先归一化（无效则不限模式）
	schema = dialect.SchemaFor(ctx, d, db, schema)
	qualified := qualify(d, schema, table)
	// 用户手写的条件：允许「WHERE 之后的部分 + 可选 ORDER BY」。
	// 排序子句要单独摘出来——COUNT(*) 带上 ORDER BY 有的库直接报错，
	// 而且排序对计数没有意义。
	customWhere, orderBy := splitOrderBy("")
	if len(rawWhere) > 0 {
		customWhere = strings.TrimSpace(rawWhere[0])
		customWhere = strings.TrimSuffix(customWhere, ";")
		if strings.Contains(customWhere, ";") {
			return nil, fmt.Errorf("筛选条件不能包含分号（不支持多语句）")
		}
		customWhere, orderBy = splitOrderBy(customWhere)
	}
	if orderBy != "" && strings.Contains(orderBy, ";") {
		return nil, fmt.Errorf("排序条件不能包含分号（不支持多语句）")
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

	query := "SELECT * FROM " + qualified + where
	if orderBy != "" {
		query += " ORDER BY " + orderBy
	}
	rows, err := db.QueryContext(ctx, d.Paginate(query, offset, limit))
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

// CountRows 精确统计单表行数（SELECT COUNT(*)）。
//
// 表列表的「行数」列只展示方言估算值，不再自动调用本方法（避免大表/多表时加压）；
// 它保留给按需精确统计的接口 GET /api/database/{id}/table/count 使用。
func (e *Executor) CountRows(ctx context.Context, cfg *conn.ConnConfig, schema, table string) (int64, error) {
	if !safeIdent(schema) || !safeIdent(table) {
		return 0, fmt.Errorf("非法的表标识符")
	}
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return 0, err
	}
	schema = dialect.SchemaFor(ctx, d, db, schema)
	var n int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+qualify(d, schema, table)).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// safeIdent 复用 ddl.go 的标识符校验，避免把请求参数直接拼进 SQL 造成注入。
func safeIdent(name string) bool { return name == "" || identRe.MatchString(name) }

// splitOrderBy 把用户输入拆成「过滤条件」和「ORDER BY 之后的部分」。
// 只认顶层（不在引号/括号内）的最后一个 ORDER BY：
// 这样 where 里出现 'order by' 字面量、或函数参数里带括号，都不会被误拆。
func splitOrderBy(cond string) (string, string) {
	s := strings.TrimSpace(cond)
	if s == "" {
		return "", ""
	}
	lower := strings.ToLower(s)
	idx := -1
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				if i+1 < len(s) && s[i+1] == quote { // '' / "" 转义的连续引号
					i++
					continue
				}
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
		if depth == 0 && quote == 0 && strings.HasPrefix(lower[i:], "order by") {
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' || s[i-1] == '\n' || s[i-1] == '\r' || s[i-1] == ')' {
				idx = i
			}
		}
	}
	if idx < 0 {
		return s, ""
	}
	return strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx+len("order by"):])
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
