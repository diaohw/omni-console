# -*- coding: utf-8 -*-
"""列级 collation/charset 与表级一致时不输出（与 SHOW CREATE TABLE 行为一致）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """	cols, err := e.Columns(ctx, cfg, schema, table)""",
    """	// 列级字符集/排序与表级一致时，MySQL 的 SHOW CREATE TABLE 会省略；
	// 这里同样省略，避免重建 DDL 出现多余子句。
	elideIfSame := func() {}

	cols, err := e.Columns(ctx, cfg, schema, table)""",
    1,
)

s = s.replace(
    """		def.Columns = append(def.Columns, ColumnChange{
			Index:      i,
			Action:     ActionAdd,
			Name:       c.Name,""",
    """		colCollation := c.Collation
		colCharset := c.Charset
		if def.Collation != "" && colCollation == def.Collation {
			colCollation = ""
			colCharset = ""
		}
		if def.Charset != "" && colCharset == def.Charset && colCollation == "" {
			colCharset = ""
		}

		def.Columns = append(def.Columns, ColumnChange{
			Index:      i,
			Action:     ActionAdd,
			Name:       c.Name,""",
    1,
)

s = s.replace(
    """			Collation:     c.Collation,
			Charset:       c.Charset,""",
    """			Collation:     colCollation,
			Charset:       colCharset,""",
    1,
)

# 去掉未使用的占位
s = s.replace("	elideIfSame := func() {}\n\n", "")

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
