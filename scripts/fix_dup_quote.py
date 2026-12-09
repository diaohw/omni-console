# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\caps.go"
s = io.open(P, encoding="utf-8").read()

dup = '\t\t\tQuote:  "double",\n\t\t\tQuote:  "double",'
if dup in s:
    s = s.replace(dup, '\t\t\tQuote:  "double",', 1)
    print("dedup pg")

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
