# -*- coding: utf-8 -*-
"""MySQL 不支持物化视图：该分组只在 PG / 达梦 显示。"""
import io
import re

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 找到 matviews 的 <Group ...> ... </Group> 整块，包一层 {!isMySQL && (...)}
m = re.search(r"( *)<Group\n\s*label=\"实体化视图\".*?\n\1</Group>\n", s, re.S)
assert m, "实体化视图分组未匹配"

block = m.group(0)
indent = m.group(1)
# 去掉末尾换行，按行加 2 空格缩进
inner = "\n".join(("  " + ln) if ln.strip() else ln for ln in block.rstrip("\n").split("\n"))
wrapped = f"{indent}{{!isMySQL && (\n{inner}\n{indent})}}\n"

s = s[: m.start()] + wrapped + s[m.end() :]
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
