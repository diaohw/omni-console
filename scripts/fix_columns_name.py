# -*- coding: utf-8 -*-
"""修改变量名避免与 state columns 冲突。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    "    const columns: ColumnChange[] = [];",
    "    const columnChanges: ColumnChange[] = [];",
)
s = s.replace("columns.push({", "columnChanges.push({")
s = s.replace(
    "      columns.length + indexes_.length + foreignKeys.length + checks_.length;",
    "      columnChanges.length + indexes_.length + foreignKeys.length + checks_.length;",
)
s = s.replace(
    "      columns,\n      indexes: indexes_,",
    "      columns: columnChanges,\n      indexes: indexes_,",
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
