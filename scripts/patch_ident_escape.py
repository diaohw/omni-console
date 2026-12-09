# -*- coding: utf-8 -*-
"""标识符：放宽校验到含连字符/空格，并在引用时转义引号（防注入）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

# 1) 校验放宽：允许字母数字 _ $ - 空格（更宽的由引用转义兜底）
s = s.replace(
    'var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*$`)',
    '// 允许连字符与空格（MySQL 库名常见 yx-scenario / platform-schema）；\n'
    '// 引号与分号由 quote() 转义保证安全，此处只做基本形态校验。\n'
    'var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$\\- ]*$`)',
    1,
)

# 2) quote 转义内部引号
s = s.replace(
    '''func quote(typ conn.ConnType, name string) string {
	if typ == conn.TypeMySQL {
		return "`" + name + "`"
	}
	return `"` + name + `"`
}''',
    '''func quote(typ conn.ConnType, name string) string {
	if typ == conn.TypeMySQL {
		// 反引号内用双反引号转义，避免拼接注入
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	// 双引号内用双写转义
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}''',
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
