# -*- coding: utf-8 -*-
"""TableDataGrid 头部加 WHERE 条件输入框。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDataGrid.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 状态
if "whereInput" not in s:
    s = s.replace(
        "  const [appliedFilters, setAppliedFilters] = useState<Record<string, string>>({});",
        "  const [appliedFilters, setAppliedFilters] = useState<Record<string, string>>({});\n"
        "  // 原始 WHERE 条件（WHERE 之后的部分）\n"
        "  const [whereInput, setWhereInput] = useState(\"\");\n"
        "  const [appliedWhere, setAppliedWhere] = useState(\"\");",
        1,
    )

# 2) load 带 where
s = s.replace(
    "  const load = (o: number, f: Record<string, string> = appliedFilters) => {",
    "  const load = (\n"
    "    o: number,\n"
    "    f: Record<string, string> = appliedFilters,\n"
    "    w: string = appliedWhere\n"
    "  ) => {",
    1,
)

# 3) pageTable 调用处传 where（找 pageTable(connId, ...) 调用）
import re
s = re.sub(
    r"pageTable\(([^;]*?)\)",
    lambda m: m.group(0) if "where" in m.group(0) else f"pageTable({m.group(1)}, undefined, w)",
    s,
    count=1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
