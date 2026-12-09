# -*- coding: utf-8 -*-
"""修复 renderGroups：用 <> 包裹多根节点，条件也用 filterBy。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 函数体加 <> 包裹
OLD_HEAD = "  const renderGroups = (db: string, st: DbState, schema?: string) => (\n"
NEW_HEAD = "  const renderGroups = (db: string, st: DbState, schema?: string) => (\n    <>\n"
assert OLD_HEAD in s
s = s.replace(OLD_HEAD, NEW_HEAD, 1)

OLD_TAIL = """                              </Group>
                            )}
  );

  /** 按模式过滤 */"""
NEW_TAIL = """                              </Group>
                            )}
    </>
  );

  /** 按模式过滤 */"""
assert OLD_TAIL in s
s = s.replace(OLD_TAIL, NEW_TAIL, 1)

# 2) 条件表达式改用 filterBy
s = s.replace("{st.tables.length > 0 && (", "{filterBy(st.tables, schema).length > 0 && (", 1)
s = s.replace("{st.views.length > 0 && (", "{filterBy(st.views, schema).length > 0 && (", 1)
s = s.replace("{st.matviews.length > 0 && (", "{filterBy(st.matviews, schema).length > 0 && (", 1)
s = s.replace("{st.procedures.length > 0 && (", "{filterBy(st.procedures, schema).length > 0 && (", 1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
