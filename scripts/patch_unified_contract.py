# -*- coding: utf-8 -*-
"""统一变更契约：columns / indexes / foreignKeys / checks / triggers + action。"""
import io
import re

# ---------------- 前端 API 类型 ----------------
P1 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s1 = io.open(P1, encoding="utf-8").read()

start = s1.index("export interface ColumnSpec {")
end = s1.index("/** 提交表结构变更（后端按数据库类型生成并执行 SQL）。 */")
NEW_TYPES = '''export interface ColumnSpec {
  name: string;
  type?: string;
  length?: number;
  scale?: number;
  nullable?: boolean;
  primaryKey?: boolean;
  default?: string | null;
  comment?: string;
}

/** 字段变更：action 决定新增 / 修改 / 删除。 */
export interface ColumnChange extends ColumnSpec {
  /** 顺序号（前端表格行序，用于稳定排序与去重时后者覆盖前者） */
  index: number;
  action: "add" | "modify" | "drop";
  /** modify 时可改名（旧名） */
  oldName?: string;
}

export interface IndexChange {
  index: number;
  action: "add" | "drop";
  name: string;
  columns?: string[];
  unique?: boolean;
}

export interface ForeignKeyChange {
  index: number;
  action: "add" | "drop";
  name: string;
  column?: string;
  refTable?: string;
  refColumn?: string;
  onDelete?: string;
  onUpdate?: string;
}

export interface CheckChange {
  index: number;
  action: "add" | "drop";
  name: string;
  expression?: string;
}

export interface TriggerChange {
  index: number;
  action: "drop";
  name: string;
}

export interface TableAlterReq {
  schema: string;
  table: string;
  /** true 表示新建表（生成 CREATE TABLE） */
  create?: boolean;
  comment?: string | null;
  columns?: ColumnChange[];
  indexes?: IndexChange[];
  foreignKeys?: ForeignKeyChange[];
  checks?: CheckChange[];
  triggers?: TriggerChange[];
}

'''
s1 = s1[:start] + NEW_TYPES + s1[end:]
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------------- TableDesigner.save() ----------------
P2 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
s2 = io.open(P2, encoding="utf-8").read()

s2 = s2.replace(
    'import type { ColumnSpec, TableAlterReq } from "../../api/database";',
    'import type {\n  CheckChange,\n  ColumnChange,\n  ColumnSpec,\n  ForeignKeyChange,\n  IndexChange,\n  TableAlterReq,\n} from "../../api/database";',
)

start = s2.index("    const spec = (c: ColumnDef): ColumnSpec => ({")
end = s2.index('    if (count === 0) return message.warning("无有效变更");')
NEW_SAVE = '''    const spec = (c: ColumnDef): ColumnSpec => ({
      name: c.name.trim(),
      type: c.type,
      length: c.length ? Number(c.length) : undefined,
      scale: c.scale ? Number(c.scale) : undefined,
      nullable: c.nullable,
      primaryKey: c.primaryKey,
      default: c.defaultValue.trim() ? c.defaultValue.trim() : null,
      comment: c.comment || undefined,
    });

    // ---- 字段：按行序生成 add / modify / drop ----
    const columns: ColumnChange[] = [];
    if (!isEdit) {
      valid.forEach((c, i) => columns.push({ index: i, action: "add", ...spec(c) }));
    } else {
      const orig = new Map(originals.map((o) => [o.name, o]));
      const matchOrig = (c: ColumnDef) => (c.origName ? orig.get(c.origName) : orig.get(c.name));

      valid.forEach((c, i) => {
        const o = matchOrig(c);
        if (!o) {
          columns.push({ index: i, action: "add", ...spec(c) });
          return;
        }
        const renamed = !!c.origName && c.origName !== c.name;
        const changed =
          o.type !== c.type ||
          o.length !== c.length ||
          o.scale !== c.scale ||
          o.nullable !== c.nullable ||
          o.defaultValue !== c.defaultValue ||
          o.comment !== c.comment;
        if (renamed || changed) {
          columns.push({
            index: i,
            action: "modify",
            ...spec(c),
            oldName: renamed ? c.origName : undefined,
          });
        }
      });

      const kept = new Set(valid.map((c) => c.origName ?? c.name));
      originals.forEach((o, i) => {
        if (!kept.has(o.name)) {
          columns.push({ index: valid.length + i, action: "drop", name: o.name });
        }
      });
    }

    // ---- 索引 ----
    const indexes_: IndexChange[] = [];
    indexes
      .filter((ix) => !ix.primary && ix.isNew && ix.name.trim() && ix.columns.trim())
      .forEach((ix, i) =>
        indexes_.push({
          index: i,
          action: "add",
          name: ix.name.trim(),
          columns: ix.columns.split(",").map((x) => x.trim()).filter(Boolean),
          unique: ix.unique,
        })
      );
    droppedIdx.forEach((n, i) => indexes_.push({ index: 1000 + i, action: "drop", name: n }));

    // ---- 外键 ----
    const foreignKeys: ForeignKeyChange[] = [];
    fks
      .filter((fk) => fk.isNew && fk.name.trim() && fk.column.trim() && fk.refTable.trim() && fk.refColumn.trim())
      .forEach((fk, i) =>
        foreignKeys.push({
          index: i,
          action: "add",
          name: fk.name.trim(),
          column: fk.column.trim(),
          refTable: fk.refTable.trim(),
          refColumn: fk.refColumn.trim(),
        })
      );
    droppedFk.forEach((n, i) => foreignKeys.push({ index: 1000 + i, action: "drop", name: n }));

    // ---- 检查 ----
    const checks_: CheckChange[] = [];
    checks
      .filter((ck) => ck.isNew && ck.name.trim() && ck.expression.trim())
      .forEach((ck, i) =>
        checks_.push({
          index: i,
          action: "add",
          name: ck.name.trim(),
          expression: ck.expression.trim(),
        })
      );
    droppedCk.forEach((n, i) => checks_.push({ index: 1000 + i, action: "drop", name: n }));

    const payload: TableAlterReq = {
      schema,
      table: tableName.trim(),
      create: !isEdit || undefined,
      columns,
      indexes: indexes_,
      foreignKeys,
      checks: checks_,
      triggers: [],
    };

    const count =
      columns.length + indexes_.length + foreignKeys.length + checks_.length;

'''
s2 = s2[:start] + NEW_SAVE + s2[end:]
io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
