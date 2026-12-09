# -*- coding: utf-8 -*-
"""SqlWorkbench：把 dataTable 状态替换为对象 tab（activeObj）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 批量替换 dataTable -> activeObj
s = s.replace("!dataTable", "!activeObj")
s = s.replace("dataTable.schema", "activeObj.schema")
s = s.replace("dataTable.table", "activeObj.table")
s = s.replace("setDataTable(null)", "setActiveObjId(null)")

# 2) 删除 state 声明
s = s.replace(
    "  const [dataTable, setDataTable] = useState<{ schema: string; table: string } | null>(null);\n",
    "",
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
