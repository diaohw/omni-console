# -*- coding: utf-8 -*-
"""IndexChange 补字段 + 生成 DDL 时支持前缀索引/表达式索引。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """type IndexChange struct {
	Index   int      `json:"index"`
	Action  string   `json:"action"` // add / drop
	Name    string   `json:"name"`
	Columns []string `json:"columns,omitempty"`
	Unique  bool     `json:"unique,omitempty"`
}""",
    """type IndexChange struct {
	Index   int      `json:"index"`
	Action  string   `json:"action"` // add / drop
	Name    string   `json:"name"`
	Columns []string `json:"columns,omitempty"`
	Unique  bool     `json:"unique,omitempty"`
	// Method 索引类型（btree / gin / BTREE …）
	Method string `json:"method,omitempty"`
	// Where 部分索引条件（PG）
	Where string `json:"where,omitempty"`
	// RawDef 原始索引定义（PG：pg_get_indexdef）
	RawDef string `json:"rawDef,omitempty"`
	// SubParts 前缀长度（MySQL sub_part；0 表示整列）
	SubParts []int `json:"subParts,omitempty"`
	// Expressions 表达式索引
	Expressions []string `json:"expressions,omitempty"`
}""",
    1,
)

OLD = """		cols := make([]string, 0, len(ix.Columns))
		for _, c := range ix.Columns {
			if err := checkIdent("索引字段", c); err != nil {
				return nil, err
			}
			cols = append(cols, quote(typ, c))
		}
		uniq := ""
		if ix.Unique {
			uniq = "UNIQUE "
		}
		out = append(out, fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)",
			uniq, quote(typ, ix.Name), tbl, strings.Join(cols, ", ")))"""

NEW = """		cols := make([]string, 0, len(ix.Columns)+len(ix.Expressions))
		for i, c := range ix.Columns {
			if err := checkIdent("索引字段", c); err != nil {
				return nil, err
			}
			// 前缀索引：col(10)
			if i < len(ix.SubParts) && ix.SubParts[i] > 0 {
				cols = append(cols, fmt.Sprintf("%s(%d)", quote(typ, c), ix.SubParts[i]))
			} else {
				cols = append(cols, quote(typ, c))
			}
		}
		// 表达式索引（MySQL 需要双括号）
		for _, e := range ix.Expressions {
			expr := strings.TrimSpace(e)
			if expr == "" {
				continue
			}
			if isMySQL {
				cols = append(cols, "("+expr+")")
			} else {
				cols = append(cols, expr)
			}
		}
		if len(cols) == 0 {
			return nil, fmt.Errorf("索引 %s 未指定字段", ix.Name)
		}
		uniq := ""
		if ix.Unique {
			uniq = "UNIQUE "
		}
		create := fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)",
			uniq, quote(typ, ix.Name), tbl, strings.Join(cols, ", "))
		if !isMySQL {
			if ix.Method != "" {
				create += " USING " + strings.ToUpper(ix.Method)
			}
			if ix.Where != "" {
				create += " WHERE " + ix.Where
			}
		}
		out = append(out, create)"""

assert OLD in s, "索引生成未匹配"
s = s.replace(OLD, NEW, 1)
io.open(P, "w", encoding="utf-8").write(s)

# snapshot 里 column 可能为 NULL（表达式索引）
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    """		var name, column, method, expr string
		var nonUnique, subPart int
		if err := rows.Scan(&name, &column, &nonUnique, &method, &subPart, &expr); err != nil {
			return nil, err
		}""",
    """		var name, method, expr string
		var column sql.NullString
		var nonUnique, subPart int
		if err := rows.Scan(&name, &column, &nonUnique, &method, &subPart, &expr); err != nil {
			return nil, err
		}""",
    1,
)
s2 = s2.replace(
    """		idx.Columns = append(idx.Columns, column)
		idx.SubParts = append(idx.SubParts, subPart)""",
    """		if column.String != "" {
			idx.Columns = append(idx.Columns, column.String)
			idx.SubParts = append(idx.SubParts, subPart)
		}""",
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)

print("ok")
