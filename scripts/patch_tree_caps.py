# -*- coding: utf-8 -*-
"""SchemaTree 用后端下发的方言能力替代 isMySQL 硬编码。"""
import io
import re

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 导入
if "useDialectCaps" not in s:
    s = s.replace(
        'import { useConnectionStore } from "../../stores/connectionStore";',
        'import { useConnectionStore } from "../../stores/connectionStore";\n'
        'import { useDialectCaps } from "../../api/dialects";',
        1,
    )

# 2) 组件里取能力
s = s.replace(
    "  const isMySQL = conn?.type === \"mysql\";",
    "  // 方言能力由后端下发（按 database / middleware / nosql 分类）\n"
    "  const caps = useDialectCaps(conn?.type);\n"
    "  const isMySQL = conn?.type === \"mysql\";",
    1,
)

# 3) 实体化视图：用 caps.supports.matview
s = s.replace("{!isMySQL && (", "{caps.supports.matview && (", 1)

# 4) 函数/存储过程命名：优先 caps.labels
s = s.replace(
    'label={isMySQL ? "存储过程" : "函数"}',
    'label={caps.labels?.procedure ?? caps.labels?.function ?? "函数"}',
    1,
)

# 5) 视图：用 caps.supports.view
s = re.sub(
    r'( *)<Group\n\s*label="视图"',
    r'\1{caps.supports.view && (\n\1<Group\n\1  label="视图"',
    s,
    count=1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
