# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s = io.open(P, encoding="utf-8").read()
s = s.replace('\t"log"\n\t"net/http"', '\t"net/http"', 1)
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
