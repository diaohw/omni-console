# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    '      const cur = currentDb || conn?.database || "";',
    '      const cur = localStorage.getItem("omni.currentDb") || conn?.database || "";',
)
s = s.replace(
    "  }, [connId, conn?.type, currentDb, conn?.database]);",
    "  }, [connId, conn?.type, conn?.database]);",
)
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
