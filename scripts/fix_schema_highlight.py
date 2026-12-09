# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

OLD = '                            const on = (schemaFilter[db] ?? "") === sch;'
NEW = """                            // 只有 1 个模式时它天然是当前模式，直接高亮
                            const only = st!.schemas.length === 1;
                            const on = only || (schemaFilter[db] ?? "") === sch;"""

assert OLD in s, "锚点未匹配"
s = s.replace(OLD, NEW, 1)
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
