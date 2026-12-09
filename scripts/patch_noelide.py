# -*- coding: utf-8 -*-
"""撤销列级 charset 省略：显式写出更安全（不依赖服务器默认值）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """		colCollation := c.Collation
		colCharset := c.Charset
		if def.Collation != "" && colCollation == def.Collation {
			colCollation = ""
			colCharset = ""
		}
		if def.Charset != "" && colCharset == def.Charset && colCollation == "" {
			colCharset = ""
		}

""",
    """		// 注意：MySQL 省略列级 charset 的规则取决于服务器默认值，
		// 因此这里始终显式写出（语义等价且更安全）。
		colCollation := c.Collation
		colCharset := c.Charset

""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
