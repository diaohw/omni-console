# -*- coding: utf-8 -*-
"""前端：新增 alterTable 封装（结构化变更）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s = io.open(P, encoding="utf-8").read()

TYPES = '''
// ---- 表结构变更（结构化，SQL 由后端生成）----

export interface ColumnSpec {
  name: string;
  type: string;
  length?: number;
  scale?: number;
  nullable: boolean;
  default?: string | null;
  comment?: string;
}

export interface IndexSpec {
  name: string;
  columns: string[];
  unique: boolean;
}

export interface ForeignKeySpec {
  name: string;
  column: string;
  refTable: string;
  refColumn: string;
  onDelete?: string;
  onUpdate?: string;
}

export interface CheckSpec {
  name: string;
  expression: string;
}

export interface TableAlterReq {
  schema: string;
  table: string;
  comment?: string | null;
  addColumns?: ColumnSpec[];
  modifyColumns?: ColumnSpec[];
  dropColumns?: string[];
  addIndexes?: IndexSpec[];
  dropIndexes?: string[];
  addForeignKeys?: ForeignKeySpec[];
  dropForeignKeys?: string[];
  addChecks?: CheckSpec[];
  dropChecks?: string[];
  dropTriggers?: string[];
}

/** 提交表结构变更（后端按数据库类型生成并执行 SQL）。 */
export async function alterTable(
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
}
'''

s = s.rstrip() + "\n" + TYPES
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
