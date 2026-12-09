# -*- coding: utf-8 -*-
"""PageTable 支持原始 WHERE 条件（rawWhere）。"""
import io

# ---------- 1) sqlexec/table.go ----------
P1 = r"E:\Workspace\omni-console\engine\internal\sqlexec\table.go"
s = io.open(P1, encoding="utf-8").read()

s = s.replace(
    "// PageTable 分页查询表数据（SELECT * 按 offset/limit，可选列过滤）。\n// filters 为「列名 → 关键字」，全部以 AND 组合，用 LIKE '%v%' 匹配。\nfunc (e *Executor) PageTable(ctx context.Context, cfg *conn.ConnConfig, schema, table string, offset, limit int, filters map[string]string) (*TableData, error) {",
    """// PageTable 分页查询表数据（SELECT * 按 offset/limit，可选列过滤）。
// filters 为「列名 → 关键字」，全部以 AND 组合，用 LIKE '%v%' 匹配。
// rawWhere 为原始条件（WHERE 之后的部分），非空时替代 filters。
func (e *Executor) PageTable(ctx context.Context, cfg *conn.ConnConfig, schema, table string, offset, limit int, filters map[string]string, rawWhere ...string) (*TableData, error) {""",
    1,
)

# 在 WHERE 拼装后追加 rawWhere 覆盖
s = s.replace(
    '''		if len(conds) > 0 {
			where = " WHERE " + strings.Join(conds, " AND ")''',
    '''		if len(conds) > 0 {
			where = " WHERE " + strings.Join(conds, " AND ")''',
    1,
)

# 在 qualified 之后插入 rawWhere 校验
s = s.replace(
    """	qualified := qualify(d, schema, table)

	cols, err := d.Columns(ctx, db, schema, table)""",
    """	qualified := qualify(d, schema, table)

	// 用户手写的 WHERE 条件：拒绝多语句，其余交给数据库解析
	customWhere := ""
	if len(rawWhere) > 0 {
		customWhere = strings.TrimSpace(rawWhere[0])
		customWhere = strings.TrimSuffix(customWhere, ";")
		if strings.Contains(customWhere, ";") {
			return nil, fmt.Errorf("筛选条件不能包含分号（不支持多语句）")
		}
	}

	cols, err := d.Columns(ctx, db, schema, table)""",
    1,
)

# 在 where 计算后覆盖
s = s.replace(
    """		if len(conds) > 0 {
			where = " WHERE " + strings.Join(conds, " AND ")
		}
	}""",
    """		if len(conds) > 0 {
			where = " WHERE " + strings.Join(conds, " AND ")
		}
	}
	if customWhere != "" {
		where = " WHERE (" + customWhere + ")"
	}""",
    1,
)

io.open(P1, "w", encoding="utf-8").write(s)

# ---------- 2) api/database.go ----------
P2 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    "	data, err := h.exec.PageTable(r.Context(), cfg, schema, table, offset, limit, filters)",
    "	data, err := h.exec.PageTable(r.Context(), cfg, schema, table, offset, limit, filters, r.URL.Query().Get(\"where\"))",
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
