# -*- coding: utf-8 -*-
import io
import re

# 1) AlterResult 定义位置：找到实际类型名
P1 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s1 = io.open(P1, encoding="utf-8").read()
m = re.search(r"export interface (\w*Alter\w*)", s1)
print("AlterResult 类型名:", m.group(1) if m else "未找到")

name = m.group(1) if m else "AlterResult"
s1 = s1.replace("Promise<AlterResult>", f"Promise<{name}>")
s1 = s1.replace("http.post<AlterResult>", f"http.post<{name}>")
io.open(P1, "w", encoding="utf-8").write(s1)

# 2) dialects.ts 加 quote 字段
P2 = r"E:\Workspace\omni-console\frontend\src\api\dialects.ts"
s2 = io.open(P2, encoding="utf-8").read()
if "quote" not in s2:
    s2 = s2.replace(
        "  labels?: Record<string, string>;",
        '  labels?: Record<string, string>;\n  /** 标识符引用风格：backtick（MySQL）/ double（PG） */\n  quote?: string;',
        1,
    )
    s2 = s2.replace(
        "  labels: {},",
        '  labels: {},\n  quote: "double",',
        1,
    )
io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
