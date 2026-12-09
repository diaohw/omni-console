# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s = io.open(P, encoding="utf-8").read()

# 修正误替换
s = s.replace("Promise<TableAlterReq>", "Promise<TableAlterResult>")
s = s.replace("http.post<TableAlterReq>", "http.post<TableAlterResult>")

# 补类型定义（若不存在）
if "export interface TableAlterResult" not in s:
    s = s.replace(
        "export async function renameTable(",
        """/** 结构变更执行结果（重命名 / 复制 / alter 通用） */
export interface TableAlterResult {
  statements: string[];
  affected: number;
}

export async function renameTable(""",
        1,
    )

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
