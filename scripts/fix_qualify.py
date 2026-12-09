# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace("qualify(typ, schema, table)", "qualByType(typ, schema, table)")
s = s.replace("qualify(typ, schema, newName)", "qualByType(typ, schema, newName)")

s = s.rstrip() + '''

// qualByType 按类型拼「schema.table」，与 qualify（需 Dialect）等价，
// 供不持有 Dialect 的纯 SQL 生成函数使用。
func qualByType(typ conn.ConnType, schema, table string) string {
	if schema != "" {
		return quote(typ, schema) + "." + quote(typ, table)
	}
	return quote(typ, table)
}
'''
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
