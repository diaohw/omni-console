# -*- coding: utf-8 -*-
"""收尾：清理 dataTable 残留、修正 isEditorView 声明顺序。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) lastTable 相关：改为打开对象 tab
OLD1 = "              onClick={() => setDataTable(lastTable)}"
NEW1 = "              onClick={() => openObjTab(\"data\", lastTable.schema, lastTable.table)}"
n1 = s.count(OLD1)
s = s.replace(OLD1, NEW1)

OLD2 = "                          onClick={() => setDataTable(lastTable)}"
NEW2 = "                          onClick={() => openObjTab(\"data\", lastTable.schema, lastTable.table)}"
n2 = s.count(OLD2)
s = s.replace(OLD2, NEW2)

# 2) 编辑器高度条件
s = s.replace(
    'className={`${dataTable || !showEditor ? "hidden" : "h-[45%] shrink-0"} border-b border-line`}',
    'className={`${activeObj || !showEditor ? "hidden" : "h-[45%] shrink-0"} border-b border-line`}',
)

# 3) 删除提前定义的 isEditorView（会用到后面才声明的 showEditor/selectedDb）
s = s.replace(
    """  // 编辑器视图：未选中库、未打开对象 tab、且显示编辑器
  const isEditorView = showEditor && !selectedDb && !activeObj;

""",
    "",
)

# 4) 工具条条件改为内联
s = s.replace(
    "      {showEditor && !selectedDb && !dataTable && (",
    "      {showEditor && !selectedDb && !activeObj && (",
)
s = s.replace(
    "      {isEditorView && (",
    "      {showEditor && !selectedDb && !activeObj && (",
)

io.open(P, "w", encoding="utf-8").write(s)
print("patched:", n1, n2)
