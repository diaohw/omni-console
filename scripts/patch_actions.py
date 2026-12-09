# -*- coding: utf-8 -*-
"""让「复制为 INSERT / SELECT」使用设置里的行数上限。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\useTableActions.tsx"
src = io.open(P, encoding="utf-8").read()

# 1) 修 copyInsert 查询
src = src.replace(
    "`SELECT * FROM ${qn(schema, table)} LIMIT `",
    "`SELECT * FROM ${qn(schema, table)} LIMIT ${limit}`",
)

# 2) 修 copySelect 查询
src = src.replace(
    "void copyText(`SELECT * FROM ${qn(schema, table)} LIMIT ;`);",
    "void copyText(`SELECT * FROM ${qn(schema, table)} LIMIT ${limit};`);",
)

# 3) 注入 limit 变量
if "const limit = useSettingsStore" not in src:
    src = src.replace(
        "  const { message, modal } = App.useApp();",
        "  const { message, modal } = App.useApp();\n"
        "  const limit = useSettingsStore((s) => s.copyInsertLimit);",
        1,
    )

# 4) 注入 import
if "settingsStore" not in src:
    src = src.replace(
        'import {\n  ClipboardPaste',
        'import { useSettingsStore } from "../../stores/settingsStore";\nimport {\n  ClipboardPaste',
        1,
    )

io.open(P, "w", encoding="utf-8").write(src)
print("ok")
