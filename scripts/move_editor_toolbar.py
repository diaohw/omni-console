# -*- coding: utf-8 -*-
"""把「执行/格式化/历史」工具条从最外层移到 tab 栏之下（内容区之内）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

# ---- 1) 摘出工具条（含缩进） ----
START = '      {/* 编辑器工具条：仅在 SQL 编辑器视图出现 */}'
END = '      {/* 主体 */}'
i = s.index(START)
j = s.index(END)
block = s[i:j]
s = s[:i] + s[j:]

# 缩进 +2（原来在顶层，现在在内容区里）
lines = block.rstrip("\n").split("\n")
indented = "\n".join(("  " + ln) if ln.strip() else ln for ln in lines)

# ---- 2) 插到 tab 栏之后 ----
ANCHOR = """            ))}
          </div>

          {selectedDb ? ("""
assert ANCHOR in s, "tab 栏末尾未匹配"
NEW_ANCHOR = """            ))}
          </div>

""" + indented + """

          {selectedDb ? ("""
s = s.replace(ANCHOR, NEW_ANCHOR, 1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
