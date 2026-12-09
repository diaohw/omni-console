# -*- coding: utf-8 -*-
"""前端：去掉独立备份调用（后端内置），并前置校验非空新增列。"""
import io

# ---------- api/database.ts ----------
P1 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    """export async function alterTable(
  id: string,
  req: TableAlterReq,
  database?: string
): Promise<{ statements: string[]; affected: number }> {
  const { data } = await http.post<{ statements: string[]; affected: number }>(
    `/database/${id}/table/alter`,
    req,
    { params: database ? { database } : undefined }
  );
  return data;
}""",
    """export async function alterTable(
  id: string,
  req: TableAlterReq,
  database?: string
): Promise<{ statements: string[]; affected: number; backupPath?: string }> {
  const { data } = await http.post<{
    statements: string[];
    affected: number;
    backupPath?: string;
  }>(`/database/${id}/table/alter`, req, {
    params: database ? { database } : undefined,
  });
  return data;
}""",
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- TableDesigner.tsx ----------
P2 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
s2 = io.open(P2, encoding="utf-8").read()

# 1) 去掉独立备份调用
OLD = """        if (isEdit && editTable) {
          try {
            const path = await backupTableDDL(connId, schema, editTable);
            message.info({ content: `原结构已备份：${path}`, duration: 5 });
          } catch {
            message.warning("原结构备份失败，继续保存");
          }
        }

        // SQL 完全由后端按数据库类型生成；前端只提交结构化变更
        const res = await alterTable("""
NEW = """        // 备份与 SQL 生成都在后端完成（执行前自动备份原结构）
        const res = await alterTable("""
assert OLD in s2, "备份调用未匹配"
s2 = s2.replace(OLD, NEW, 1)

# 2) 成功提示带备份信息
s2 = s2.replace(
    """          message.success(`结构已更新（${res.statements.length} 条语句）`);""",
    """          message.success(
            res.backupPath
              ? `结构已更新（${res.statements.length} 条语句），原结构已备份`
              : `结构已更新（${res.statements.length} 条语句）`
          );""",
)

# 3) 前置校验：新增非空列必须有默认值（PG/DM）
OLD_COUNT = """    const count =
      columnChanges.length + indexes_.length + foreignKeys.length + checks_.length;"""
NEW_COUNT = """    // 前置校验：已有数据的表新增 NOT NULL 列必须有默认值（PG / 达梦无法为历史行填 NULL）
    if (isEdit && !isMySQL) {
      const bad = columnChanges.find(
        (c) => c.action === "add" && !c.nullable && (c.default === null || c.default === undefined || c.default === "")
      );
      if (bad) {
        return message.warning(
          `新增非空字段「${bad.name}」需要指定默认值，或允许该字段为 NULL`
        );
      }
    }

    const count =
      columnChanges.length + indexes_.length + foreignKeys.length + checks_.length;"""
assert OLD_COUNT in s2, "count 段未匹配"
s2 = s2.replace(OLD_COUNT, NEW_COUNT, 1)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
