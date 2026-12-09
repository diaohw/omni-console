# -*- coding: utf-8 -*-
"""改为输出 SQL 注释（COMMENT ON TABLE / COLUMN），不再用 -- 行注释。"""
import io

P = r"E:\Workspace\omni-console\engine\cmd\schemadump\main.go"
s = io.open(P, encoding="utf-8").read()

# 1) 列注释不再插到定义里
s = s.replace(
    """		// 注释独立成行（放在定义之前），避免把行尾逗号注释掉
		if c, ok := columnComments[table+"."+name]; ok {
			line = "  -- " + c + "\\n" + line
		}
		defs = append(defs, line)""",
    """		defs = append(defs, line)""",
    1,
)

# 2) 记录列注释，稍后统一输出 COMMENT ON COLUMN
s = s.replace(
    """		if comment != "" {
			comments = append(comments, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;",
				quote(table), quote(name), quoteStr(comment)))
		}""",
    """		// 优先用内置说明，其次是数据库里已有的注释
		desc := columnComments[table+"."+name]
		if desc == "" {
			desc = comment
		}
		if desc != "" {
			comments = append(comments, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;",
				quote(table), quote(name), quoteStr(desc)))
		}""",
    1,
)

# 3) 表注释改为 COMMENT ON TABLE
s = s.replace(
    """	var b strings.Builder
	if c, ok := tableComments[table]; ok {
		fmt.Fprintf(&b, "-- %s\\n", c)
	}
	fmt.Fprintf(&b, "CREATE TABLE %s (\\n%s\\n);\\n", quote(table), strings.Join(defs, ",\\n"))""",
    """	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s (\\n%s\\n);\\n", quote(table), strings.Join(defs, ",\\n"))
	if c, ok := tableComments[table]; ok {
		fmt.Fprintf(&b, "COMMENT ON TABLE %s IS %s;\\n", quote(table), quoteStr(c))
	}""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
