package sqlexec

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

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
			if cfg.Type == conn.TypeClickHouse {
				// ClickHouse 的数值/日期列不支持隐式转 String 后 LIKE，
				// 统一通过 toString 匹配；字符串字面量按 ClickHouse 规则转义反斜杠。
				conds = append(conds, "toString("+d.EscapeIdent(col)+") LIKE "+chStringLiteral("%"+val+"%"))
			} else {
				conds = append(conds, d.EscapeIdent(col)+" LIKE '%"+escaped+"%'")
			}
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

	// 以实际结果集的列清单对齐元数据，而不是假设 SELECT * 返回的列与 Columns() 完全一致：
	// ClickHouse 的 SELECT * 不返回 ALIAS / MATERIALIZED / EPHEMERAL 列，但 system.columns
	// 会列出它们（且列数可能随版本变化）。否则 Scan 会报
	// "sql: expected N destination arguments in Scan, not M"。
	resultNames, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	resultCols := alignColumns(resultNames, cols)

	out := &TableData{
		Columns: resultCols,
		Rows:    [][]any{},
		Total:   total,
		Offset:  offset,
		Limit:   limit,
	}
	for rows.Next() {
		values := make([]any, len(resultCols))
		ptrs := make([]any, len(resultCols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]any, len(resultCols))
		for i, v := range values {
			row[i] = normalize(v)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, rows.Err()
}

// alignColumns 把结果集的实际列名与方言列的元数据对齐。
// 结果集多出的列（元数据缺失）保留仅含名称的占位列；结果集缺少的列（如 ClickHouse
// SELECT * 排除的 ALIAS / MATERIALIZED 列）不进入结果，从而保证 Columns 与每行值一一对应。
func alignColumns(resultNames []string, meta []dialect.ColumnMeta) []dialect.ColumnMeta {
	byName := make(map[string]dialect.ColumnMeta, len(meta))
	for _, c := range meta {
		byName[c.Name] = c
	}
	out := make([]dialect.ColumnMeta, len(resultNames))
	for i, name := range resultNames {
		if c, ok := byName[name]; ok {
			out[i] = c
		} else {
			out[i] = dialect.ColumnMeta{Name: name}
		}
	}
	return out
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

// chColumnTypes 读取 ClickHouse 表的列元数据（按列名索引）；失败时返回空表，
// 仅用于写入时的时间字符串归一化，不阻断主流程。
func (e *Executor) chColumnTypes(ctx context.Context, cfg *conn.ConnConfig, schema, table string) map[string]dialect.ColumnMeta {
	out := map[string]dialect.ColumnMeta{}
	cols, err := e.Columns(ctx, cfg, schema, table)
	if err != nil {
		return out
	}
	for _, c := range cols {
		out[c.Name] = c
	}
	return out
}

func chNormalizeTimeMap(meta map[string]dialect.ColumnMeta, in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = chNormalizeTimeValue(meta, k, v)
	}
	return out
}

// chNormalizeTimeValue 把前端回传的 RFC3339 时间字符串（结果集统一格式）归一成
// ClickHouse DateTime/Date 可解析的 `YYYY-MM-DD HH:MM:SS` 形式，避免行编辑/删除的
// WHERE 条件因为带 T 和时区偏移而报 Cannot parse DateTime。
func chNormalizeTimeValue(meta map[string]dialect.ColumnMeta, col string, v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	m, ok := meta[col]
	if !ok {
		return v
	}
	typ := strings.ToLower(strings.TrimSpace(m.RawType))
	if typ == "" {
		typ = strings.ToLower(strings.TrimSpace(m.DataType))
	}
	for {
		if strings.HasPrefix(typ, "nullable(") && strings.HasSuffix(typ, ")") {
			typ = strings.TrimSpace(typ[len("nullable(") : len(typ)-1])
			continue
		}
		if strings.HasPrefix(typ, "lowcardinality(") && strings.HasSuffix(typ, ")") {
			typ = strings.TrimSpace(typ[len("lowcardinality(") : len(typ)-1])
			continue
		}
		break
	}
	isDateTime := strings.HasPrefix(typ, "datetime")
	// 注意 "datetime" 也以 "date" 开头，必须先判定 DateTime，否则时间会被截成日期。
	isDate := !isDateTime && strings.HasPrefix(typ, "date")
	if !isDateTime && !isDate {
		return v
	}
	var t time.Time
	var err error
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
		t, err = time.Parse(layout, strings.TrimSpace(s))
		if err == nil {
			break
		}
	}
	if err != nil {
		// 已经是 ClickHouse 可解析的本地时间/日期字符串（或其它自由输入），原样交给服务端校验
		return v
	}
	if isDate {
		return t.Format("2006-01-02")
	}
	if strings.HasPrefix(typ, "datetime64") {
		return t.Format("2006-01-02 15:04:05.999999999")
	}
	return t.Format("2006-01-02 15:04:05")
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
	return e.UpdateRowDefaults(ctx, cfg, schema, table, set, nil, where)
}

// UpdateRowDefaults 按 where 条件更新表数据，并把 defaults 中的列设置为 DEFAULT。
// 供“使用默认值”快捷操作与批量变更使用；ClickHouse mutation 不支持 DEFAULT，会直接返回错误。
func (e *Executor) UpdateRowDefaults(ctx context.Context, cfg *conn.ConnConfig, schema, table string, set map[string]any, defaults []string, where map[string]any) (*ExecResult, error) {
	if len(where) == 0 {
		return nil, fmt.Errorf("缺少 WHERE 条件")
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	if cfg.Type == conn.TypeClickHouse {
		// ClickHouse 不支持标准 UPDATE：走 ALTER TABLE ... UPDATE mutation（同步等待完成）
		if len(set) == 0 && len(defaults) == 0 {
			return nil, fmt.Errorf("没有要更新的字段")
		}
		if len(defaults) > 0 {
			return nil, fmt.Errorf("ClickHouse 不支持设置为 DEFAULT 的更新")
		}
		meta := e.chColumnTypes(ctx, cfg, schema, table)
		set = chNormalizeTimeMap(meta, set)
		where = chNormalizeTimeMap(meta, where)
		return e.Exec(ctx, cfg, buildClickHouseUpdate(d, qualify(d, schema, table), set, where))
	}
	if len(set) == 0 && len(defaults) == 0 {
		return nil, fmt.Errorf("没有要更新的字段")
	}
	for _, c := range defaults {
		if strings.TrimSpace(c) == "" {
			return nil, fmt.Errorf("默认值列名不能为空")
		}
		if _, exists := set[c]; exists {
			return nil, fmt.Errorf("列 %q 同时出现在 set 与 defaults 中", c)
		}
	}
	return e.Exec(ctx, cfg, buildUpdateWithDefaults(d, qualify(d, schema, table), set, defaults, where))
}

// InsertRow 插入一行。
func (e *Executor) InsertRow(ctx context.Context, cfg *conn.ConnConfig, schema, table string, cols []string, values []any) (*ExecResult, error) {
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	if len(cols) != len(values) {
		return nil, fmt.Errorf("列与值的数量不一致（列 %d 个，值 %d 个）", len(cols), len(values))
	}
	if cfg.Type == conn.TypeClickHouse {
		// ClickHouse 的 INSERT 走独立字面量转义（反斜杠是转义符）
		meta := e.chColumnTypes(ctx, cfg, schema, table)
		vals := make([]any, len(values))
		copy(vals, values)
		for i, c := range cols {
			if i < len(vals) {
				vals[i] = chNormalizeTimeValue(meta, c, vals[i])
			}
		}
		return e.Exec(ctx, cfg, buildClickHouseInsert(d, qualify(d, schema, table), cols, vals))
	}
	return e.Exec(ctx, cfg, buildInsert(d, qualify(d, schema, table), cols, values))
}

// DeleteRow 按 where 条件删除数据。
func (e *Executor) DeleteRow(ctx context.Context, cfg *conn.ConnConfig, schema, table string, where map[string]any) (*ExecResult, error) {
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	if cfg.Type == conn.TypeClickHouse {
		// ClickHouse 不支持标准 DELETE：走 ALTER TABLE ... DELETE mutation（同步等待完成）
		if len(where) == 0 {
			return nil, fmt.Errorf("缺少 WHERE 条件")
		}
		meta := e.chColumnTypes(ctx, cfg, schema, table)
		where = chNormalizeTimeMap(meta, where)
		return e.Exec(ctx, cfg, buildClickHouseDelete(d, qualify(d, schema, table), where))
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
	return buildUpdateWithDefaults(d, table, set, nil, where)
}

// buildUpdateWithDefaults 生成 UPDATE；列名排序保证 SQL 稳定，NULL 条件使用 IS NULL。
func buildUpdateWithDefaults(d dialect.Dialect, table string, set map[string]any, defaults []string, where map[string]any) string {
	exprs := map[string]string{}
	for k, v := range set {
		exprs[k] = formatValueFor(d, v)
	}
	for _, k := range defaults {
		exprs[k] = "DEFAULT"
	}
	keys := make([]string, 0, len(exprs))
	for k := range exprs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sets := make([]string, 0, len(keys))
	for _, k := range keys {
		sets = append(sets, d.EscapeIdent(k)+"="+exprs[k])
	}
	var conds []string
	for _, k := range sortedMapKeys(where) {
		if where[k] == nil {
			conds = append(conds, d.EscapeIdent(k)+" IS NULL")
		} else {
			conds = append(conds, d.EscapeIdent(k)+"="+formatValueFor(d, where[k]))
		}
	}
	return fmt.Sprintf("UPDATE %s SET %s WHERE %s", table, strings.Join(sets, ", "), strings.Join(conds, " AND "))
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func buildInsert(d dialect.Dialect, table string, cols []string, values []any) string {
	var cs, vs []string
	for i, c := range cols {
		cs = append(cs, d.EscapeIdent(c))
		vs = append(vs, formatValueFor(d, values[i]))
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(cs, ", "), strings.Join(vs, ", "))
}

// buildClickHouseInsert 生成 ClickHouse 的单行 INSERT，值使用 ClickHouse 转义规则。
func buildClickHouseInsert(d dialect.Dialect, table string, cols []string, values []any) string {
	cs := make([]string, 0, len(cols))
	vs := make([]string, 0, len(values))
	for i, c := range cols {
		cs = append(cs, d.EscapeIdent(c))
		var v any
		if i < len(values) {
			v = values[i]
		}
		vs = append(vs, chFormatValue(v))
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(cs, ", "), strings.Join(vs, ", "))
}

func buildDelete(d dialect.Dialect, table string, where map[string]any) string {
	var conds []string
	for _, k := range sortedMapKeys(where) {
		if where[k] == nil {
			conds = append(conds, d.EscapeIdent(k)+" IS NULL")
		} else {
			conds = append(conds, d.EscapeIdent(k)+"="+formatValueFor(d, where[k]))
		}
	}
	return fmt.Sprintf("DELETE FROM %s WHERE %s", table, strings.Join(conds, " AND "))
}

// buildClickHouseUpdate 生成 ClickHouse mutation 形式的数据更新：
//
//	ALTER TABLE t UPDATE c1 = v1, c2 = v2 WHERE k = v SETTINGS mutations_sync = 1
//
// mutations_sync=1 表示等待当前副本 mutation 完成后再返回，后续查询才能读到新值。
func buildClickHouseUpdate(d dialect.Dialect, table string, set, where map[string]any) string {
	return fmt.Sprintf("ALTER TABLE %s UPDATE %s WHERE %s SETTINGS mutations_sync = 1",
		table, chAssignments(d, set), chConditions(d, where))
}

// buildClickHouseDelete 生成 ClickHouse mutation 形式的按条件删除：
//
//	ALTER TABLE t DELETE WHERE k = v SETTINGS mutations_sync = 1
func buildClickHouseDelete(d dialect.Dialect, table string, where map[string]any) string {
	return fmt.Sprintf("ALTER TABLE %s DELETE WHERE %s SETTINGS mutations_sync = 1",
		table, chConditions(d, where))
}

// chAssignments 按列名排序生成 UPDATE 的赋值列表（输出稳定，便于测试与审计）。
func chAssignments(d dialect.Dialect, set map[string]any) string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = d.EscapeIdent(k) + " = " + chFormatValue(set[k])
	}
	return strings.Join(parts, ", ")
}

// chConditions 按列名排序生成 WHERE 条件；NULL 用 IS NULL（= NULL 永远不成立）。
func chConditions(d dialect.Dialect, where map[string]any) string {
	keys := make([]string, 0, len(where))
	for k := range where {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		if where[k] == nil {
			parts[i] = d.EscapeIdent(k) + " IS NULL"
		} else {
			parts[i] = d.EscapeIdent(k) + " = " + chFormatValue(where[k])
		}
	}
	return strings.Join(parts, " AND ")
}

// chFormatValue 把来自 JSON 请求的值转成 ClickHouse SQL 字面量（与 formatValue 同语义，
// 但字符串按 ClickHouse 规则转义反斜杠/控制字符，布尔统一写成 1/0）。
func chFormatValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "1"
		}
		return "0"
	case string:
		return chStringLiteral(t)
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			parts[i] = chFormatValue(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []string:
		parts := make([]string, len(t))
		for i, item := range t {
			parts[i] = chStringLiteral(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = chStringLiteral(k) + ": " + chFormatValue(t[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		return fmt.Sprintf("%v", v)
	}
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

// formatValueFor 按方言生成 SQL 字面量。PostgreSQL / 达梦（standard_conforming_strings）
// 的普通字符串里反斜杠不是转义符；MySQL 默认把它当转义符，所以字符串必须按 MySQL 规则
// 处理（反斜杠加倍、控制字符写成 \n 等），否则从 CSV/JSON 导入的 `{"a":"x\"y"}`、
// `C:\tmp` 这类文本会被数据库“吃掉”反斜杠，写入后变成非法 JSON 或别的值。
func formatValueFor(d dialect.Dialect, v any) string {
	if d.ID() == conn.TypeMySQL {
		if s, ok := v.(string); ok {
			return mysqlStringLiteral(s)
		}
	}
	return formatValue(v)
}

// mysqlStringLiteral 按 MySQL 默认 sql_mode（反斜杠转义开启）的规则转义字符串。
func mysqlStringLiteral(s string) string {
	return "'" + strings.NewReplacer(
		`\`, `\\`,
		`'`, `''`,
		"\n", `\n`,
		"\r", `\r`,
		"\t", `\t`,
		"\x00", `\0`,
		"\x1a", `\Z`,
	).Replace(s) + "'"
}
