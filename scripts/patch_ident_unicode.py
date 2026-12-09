# -*- coding: utf-8 -*-
"""标识符支持中文等非 ASCII；安全由 quote() 转义保证。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    '// 允许连字符与空格（MySQL 库名常见 yx-scenario / platform-schema）；\n'
    '// 引号与分号由 quote() 转义保证安全，此处只做基本形态校验。\n'
    'var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$\\- ]*$`)',
    '// 标识符允许中文、连字符、空格等（MySQL 库名/约束名常见）；\n'
    '// 安全性由 quote() 的引号转义保证，这里只排除控制字符与语句分隔符。\n'
    'var identRe = regexp.MustCompile("^[^\\x00-\\x1f`\\";\\\\\\\\/]+$")',
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
