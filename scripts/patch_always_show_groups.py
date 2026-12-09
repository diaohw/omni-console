# -*- coding: utf-8 -*-
"""视图 / 实体化视图 / 函数 分组始终显示（空时 count=0）。"""
import io
import re

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

for name in ("views", "matviews", "procedures"):
    # 去掉 `{filterBy(st.X, schema).length > 0 && (` 包一层
    pat = re.compile(
        r"\{filterBy\(st\." + name + r", schema\)\.length > 0 && \(\n(.*?)\n\s*\)\}",
        re.S,
    )
    m = pat.search(s)
    if not m:
        print(f"skip {name}")
        continue
    inner = m.group(1)
    # 去掉一层缩进
    inner = "\n".join(ln[2:] if ln.startswith("  ") else ln for ln in inner.split("\n"))
    s = s[: m.start()] + inner + s[m.end() :]
    print(f"unwrap {name}")

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
