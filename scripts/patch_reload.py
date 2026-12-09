# -*- coding: utf-8 -*-
"""左侧树操作后按「当前库」刷新（schema 与库不同）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
src = io.open(P, encoding="utf-8").read()

OLD = "void reloadDb(schema)"
NEW = 'void reloadDb(localStorage.getItem("omni.currentDb") || schema)'

n = src.count(OLD)
src = src.replace(OLD, NEW)

io.open(P, "w", encoding="utf-8").write(src)
print("replaced", n)
