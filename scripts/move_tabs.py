# -*- coding: utf-8 -*-
"""把 tab 栏从工作台最顶部移到「内容区顶部」（左侧树右侧）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

START = "      {/* Tab 栏：查询 tab + 对象 tab（浏览数据 / 设计表），始终显示 */}"
END_MARK = "      </div>\n\n      {/* 编辑器工具条"

i = s.index(START)
j = s.index(END_MARK, i) + len("      </div>\n")
block = s[i:j]
s = s[:i] + s[j:]

ANCHOR = '        <div className="flex min-w-0 flex-1 flex-col">\n'
k = s.index(ANCHOR) + len(ANCHOR)

# 原缩进 6 空格 → 目标 10 空格，整体加 4
indented = "\n".join(("    " + line) if line.strip() else line for line in block.rstrip("\n").split("\n"))
s = s[:k] + indented + "\n\n" + s[k:]

io.open(P, "w", encoding="utf-8").write(s)
print("moved")
