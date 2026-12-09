# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    'import { useEffect, useRef, useState } from "react";',
    'import { useEffect, useMemo, useRef, useState } from "react";',
)
s = s.replace(
    "Array.from(new Set(tables.map((t) => t.schema).filter(Boolean))).sort()",
    "Array.from(new Set<string>(tables.map((t) => t.schema).filter(Boolean))).sort()",
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
