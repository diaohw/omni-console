# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    "  nullable: boolean;\n  default?: string | null;\n  comment?: string;\n}",
    "  nullable: boolean;\n  /** 是否主键（仅新建表时生效） */\n  primaryKey?: boolean;\n  default?: string | null;\n  comment?: string;\n}",
)
s = s.replace(
    "export interface TableAlterReq {\n  schema: string;\n  table: string;",
    "export interface TableAlterReq {\n  schema: string;\n  table: string;\n  /** true 表示新建表（生成 CREATE TABLE） */\n  create?: boolean;",
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
