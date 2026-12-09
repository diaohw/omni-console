# -*- coding: utf-8 -*-
"""索引注释采集与重建。"""
import io

# 1) IndexMeta 加 Comment
P1 = r"E:\Workspace\omni-console\engine\internal\dialect\dialect.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    """	// Expressions 表达式索引的表达式（MySQL 8.0.13+）
	Expressions []string `json:"expressions,omitempty"`""",
    """	// Expressions 表达式索引的表达式（MySQL 8.0.13+）
	Expressions []string `json:"expressions,omitempty"`
	// Comment 索引注释（MySQL index_comment）
	Comment string `json:"comment,omitempty"`""",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# 2) MySQL 采集 index_comment
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    '''		q := "SELECT index_name, column_name, non_unique, index_type, COALESCE(sub_part, 0), " +
			exprCol + " FROM information_schema.statistics WHERE table_name = '" + table + "'"''',
    '''		q := "SELECT index_name, column_name, non_unique, index_type, COALESCE(sub_part, 0), " +
			exprCol + ", COALESCE(index_comment, '')" +
			" FROM information_schema.statistics WHERE table_name = '" + table + "'"''',
    1,
)
s2 = s2.replace(
    """		var name, method, expr string
		var column sql.NullString
		var nonUnique, subPart int
		if err := rows.Scan(&name, &column, &nonUnique, &method, &subPart, &expr); err != nil {""",
    """		var name, method, expr, comment string
		var column sql.NullString
		var nonUnique, subPart int
		if err := rows.Scan(&name, &column, &nonUnique, &method, &subPart, &expr, &comment); err != nil {""",
    1,
)
s2 = s2.replace(
    """		if expr != "" {
			idx.Expressions = append(idx.Expressions, expr)
		}""",
    """		if expr != "" {
			idx.Expressions = append(idx.Expressions, expr)
		}
		if comment != "" {
			idx.Comment = comment
		}""",
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)

# 3) IndexChange 加 Comment + 生成 DDL 时输出
P3 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s3 = io.open(P3, encoding="utf-8").read()
s3 = s3.replace(
    """	// Expressions 表达式索引
	Expressions []string `json:"expressions,omitempty"`
}""",
    """	// Expressions 表达式索引
	Expressions []string `json:"expressions,omitempty"`
	// Comment 索引注释（MySQL）
	Comment string `json:"comment,omitempty"`
}""",
    1,
)
s3 = s3.replace(
    """		if !isMySQL {
			if ix.Method != "" {
				create += " USING " + strings.ToUpper(ix.Method)
			}
			if ix.Where != "" {
				create += " WHERE " + ix.Where
			}
		}""",
    """		if !isMySQL {
			if ix.Method != "" {
				create += " USING " + strings.ToUpper(ix.Method)
			}
			if ix.Where != "" {
				create += " WHERE " + ix.Where
			}
		} else if ix.Comment != "" {
			create += " COMMENT " + sqlStr(ix.Comment)
		}""",
    1,
)
io.open(P3, "w", encoding="utf-8").write(s3)

# 4) snapshot 传 Comment
P4 = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s4 = io.open(P4, encoding="utf-8").read()
s4 = s4.replace(
    """				SubParts:    ix.SubParts,
				Expressions: ix.Expressions,""",
    """				SubParts:    ix.SubParts,
				Expressions: ix.Expressions,
				Comment:     ix.Comment,""",
    1,
)
io.open(P4, "w", encoding="utf-8").write(s4)
print("ok")
