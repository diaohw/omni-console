# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s = io.open(P, encoding="utf-8").read()
if '\t"strings"\n' not in s:
    s = s.replace('\t"database/sql"\n', '\t"database/sql"\n\t"strings"\n', 1)
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
