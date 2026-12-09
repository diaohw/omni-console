# -*- coding: utf-8 -*-
"""前端：query/exec 传 schema 参数；切库时表树同步。"""
import io
import re

# ---------- 1) api/database.ts ----------
P1 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s1 = io.open(P1, encoding="utf-8").read()

# 给 queryDatabase / execDatabase 追加 schema 参数
s1 = re.sub(
    r"export async function queryDatabase\(\s*id: string,\s*sql: string,\s*limit\?: number,\s*database\?: string\s*\)",
    "export async function queryDatabase(\n  id: string,\n  sql: string,\n  limit?: number,\n  database?: string,\n  schema?: string\n)",
    s1,
)
s1 = re.sub(
    r"export async function execDatabase\(\s*id: string,\s*sql: string,\s*database\?: string\s*\)",
    "export async function execDatabase(\n  id: string,\n  sql: string,\n  database?: string,\n  schema?: string\n)",
    s1,
)
# params 带上 schema
s1 = s1.replace(
    "params: { limit, database },",
    "params: { limit, database, schema },",
)
s1 = s1.replace(
    "params: database ? { database } : undefined,",
    "params: database || schema ? { database, schema } : undefined,",
)

io.open(P1, "w", encoding="utf-8").write(s1)
print("api.ts ok")
