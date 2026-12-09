# -*- coding: utf-8 -*-
"""让数据网格使用设置里的每页行数与 NULL 显示方式。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDataGrid.tsx"
src = io.open(P, encoding="utf-8").read()

# 1) 去掉常量，改为组件内读取设置
src = src.replace("const PAGE_SIZE = 50;\n\n", "")

src = src.replace(
    "export default function TableDataGrid({ connId, schema, table }: Props) {",
    "export default function TableDataGrid({ connId, schema, table }: Props) {\n"
    "  const pageSize = useSettingsStore((s) => s.pageSize);\n"
    "  const nullDisplay = useSettingsStore((s) => s.nullDisplay);",
)

# 2) PAGE_SIZE -> pageSize
src = src.replace("PAGE_SIZE", "pageSize")

# 3) 单元格 NULL 按设置显示
src = src.replace(
    '                      {formatDisplay(value)}',
    '                      {value === null || value === undefined\n'
    '                        ? nullDisplay\n'
    '                        : formatDisplay(value)}',
)

# 4) 导入 settings store
src = src.replace(
    'import { useTableActions } from "./useTableActions";',
    'import { useTableActions } from "./useTableActions";\n'
    'import { useSettingsStore } from "../../stores/settingsStore";',
)

io.open(P, "w", encoding="utf-8").write(src)
print("ok")
