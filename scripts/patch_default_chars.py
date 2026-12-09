# -*- coding: utf-8 -*-
"""放宽默认值字符集（字符串已加引号转义）；sqlStr 转义换行符。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    'var defaultRe = regexp.MustCompile(`^[A-Za-z0-9_().\'"\\-\\s:+]+$`)',
    '// 默认值允许除控制字符与反斜杠外的字符：字符串值已由 normalizeDefault\n'
    '// 统一加引号，引号内特殊字符（#、/、空格等）是安全的。\n'
    'var defaultRe = regexp.MustCompile("^[^\\\\x00-\\\\x1f\\\\\\\\]+$")',
    1,
)

s = s.replace(
    '''func sqlStr(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }''',
    '''// sqlStr 把字符串字面量安全地嵌入 DDL：
// 单引号双写，换行/回车转义为 \\n / \\r（避免 DDL 出现多行）。
func sqlStr(s string) string {
	s = strings.ReplaceAll(s, "'", "''")
	s = strings.ReplaceAll(s, "\\r\\n", "\\\\r\\\\n")
	s = strings.ReplaceAll(s, "\\r", "\\\\r")
	s = strings.ReplaceAll(s, "\\n", "\\\\n")
	return "'" + s + "'"
}''',
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
