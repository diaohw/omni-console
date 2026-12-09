# -*- coding: utf-8 -*-
"""修正 PG Columns 的 Scan 顺序（与 SQL 列顺序一致）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\postgres.go"
s = io.open(P, encoding="utf-8").read()

OLD = """		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale,
			&isPK, &comment, &autoInc, &generated); err != nil {
			return nil, err
		}"""
NEW = """		// 顺序必须与 SQL 一致：..., length, scale, autoInc, generated, isPK, comment
		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale,
			&autoInc, &generated, &isPK, &comment); err != nil {
			return nil, err
		}"""
assert OLD in s, "Scan 未匹配"
s = s.replace(OLD, NEW, 1)
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
