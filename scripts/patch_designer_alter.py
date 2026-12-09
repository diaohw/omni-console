# -*- coding: utf-8 -*-
"""TableDesigner：保存改为提交结构化变更（不再前端拼 SQL）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) import
s = s.replace(
    'import {\n  backupTableDDL,\n  execDatabase,',
    'import {\n  alterTable,\n  backupTableDDL,\n  execDatabase,',
)
s = s.replace(
    '} from "../../api/database";\nimport { useConnectionStore }',
    '} from "../../api/database";\nimport type { ColumnSpec, TableAlterReq } from "../../api/database";\nimport { useConnectionStore }',
)

# 2) 已删除的已有对象
s = s.replace(
    "  const [selIdx, setSelIdx] = useState(0);",
    "  const [selIdx, setSelIdx] = useState(0);\n"
    "  // 已删除的「已有对象」名称（保存时提交 DROP）\n"
    "  const [droppedIdx, setDroppedIdx] = useState<string[]>([]);\n"
    "  const [droppedFk, setDroppedFk] = useState<string[]>([]);\n"
    "  const [droppedCk, setDroppedCk] = useState<string[]>([]);",
)

# 3) 删除时记录
s = s.replace(
    """    if (target.primary) return message.warning("主键索引不可删除，请在「字段」tab 调整主键");
    setIndexes((s) => s.filter((_, i) => i !== selIdx));""",
    """    if (target.primary) return message.warning("主键索引不可删除，请在「字段」tab 调整主键");
    if (!target.isNew) setDroppedIdx((prev) => [...prev, target.name]);
    setIndexes((s) => s.filter((_, i) => i !== selIdx));""",
)
s = s.replace(
    """    if (!fks[selFk]) return message.warning("请先选择一个外键");
    setFks((s) => s.filter((_, i) => i !== selFk));""",
    """    const fk = fks[selFk];
    if (!fk) return message.warning("请先选择一个外键");
    if (!fk.isNew) setDroppedFk((prev) => [...prev, fk.name]);
    setFks((s) => s.filter((_, i) => i !== selFk));""",
)
s = s.replace(
    """    if (!checks[selCk]) return message.warning("请先选择一个检查约束");
    setChecks((s) => s.filter((_, i) => i !== selCk));""",
    """    const ck = checks[selCk];
    if (!ck) return message.warning("请先选择一个检查约束");
    if (!ck.isNew) setDroppedCk((prev) => [...prev, ck.name]);
    setChecks((s) => s.filter((_, i) => i !== selCk));""",
)

# 4) 重写 save()
OLD_SAVE_START = "  const save = () => {"
i = s.index(OLD_SAVE_START)
j = s.index("\n  const cur = columns[selected];", i)
NEW_SAVE = '''  const save = () => {
    if (!tableName.trim()) return message.warning("请输入表名");
    const valid = columns.filter((c) => c.name.trim());
    if (!valid.length) return message.warning("请至少定义一列");

    const spec = (c: ColumnDef): ColumnSpec => ({
      name: c.name.trim(),
      type: c.type,
      length: c.length ? Number(c.length) : undefined,
      scale: c.scale ? Number(c.scale) : undefined,
      nullable: c.nullable,
      primaryKey: c.primaryKey,
      default: c.defaultValue.trim() ? c.defaultValue.trim() : null,
      comment: c.comment || undefined,
    });

    const addIndexes = indexes
      .filter((ix) => ix.isNew && !ix.primary && ix.name.trim() && ix.columns.trim())
      .map((ix) => ({
        name: ix.name.trim(),
        columns: ix.columns.split(",").map((x) => x.trim()).filter(Boolean),
        unique: ix.unique,
      }));
    const addForeignKeys = fks
      .filter((fk) => fk.isNew && fk.name.trim() && fk.column.trim() && fk.refTable.trim() && fk.refColumn.trim())
      .map((fk) => ({
        name: fk.name.trim(),
        column: fk.column.trim(),
        refTable: fk.refTable.trim(),
        refColumn: fk.refColumn.trim(),
      }));
    const addChecks = checks
      .filter((ck) => ck.isNew && ck.name.trim() && ck.expression.trim())
      .map((ck) => ({ name: ck.name.trim(), expression: ck.expression.trim() }));

    let payload: TableAlterReq;
    if (!isEdit) {
      payload = {
        schema,
        table: tableName.trim(),
        create: true,
        addColumns: valid.map(spec),
        addIndexes,
        addForeignKeys,
        addChecks,
      };
    } else {
      const orig = new Map(originals.map((o) => [o.name, o]));
      payload = {
        schema,
        table: tableName.trim(),
        addColumns: valid.filter((c) => !orig.has(c.name)).map(spec),
        modifyColumns: valid
          .filter((c) => {
            const o = orig.get(c.name);
            if (!o) return false;
            return (
              o.type !== c.type ||
              o.length !== c.length ||
              o.scale !== c.scale ||
              o.nullable !== c.nullable ||
              o.defaultValue !== c.defaultValue ||
              o.comment !== c.comment
            );
          })
          .map(spec),
        dropColumns: originals.filter((o) => !valid.some((c) => c.name === o.name)).map((o) => o.name),
        addIndexes,
        dropIndexes: droppedIdx,
        addForeignKeys,
        dropForeignKeys: droppedFk,
        addChecks,
        dropChecks: droppedCk,
      };
    }

    const count =
      (payload.addColumns?.length ?? 0) +
      (payload.modifyColumns?.length ?? 0) +
      (payload.dropColumns?.length ?? 0) +
      (payload.addIndexes?.length ?? 0) +
      (payload.dropIndexes?.length ?? 0) +
      (payload.addForeignKeys?.length ?? 0) +
      (payload.dropForeignKeys?.length ?? 0) +
      (payload.addChecks?.length ?? 0) +
      (payload.dropChecks?.length ?? 0);
    if (count === 0) return message.warning("无有效变更");

    setSaving(true);
    void (async () => {
      try {
        if (isEdit && editTable) {
          try {
            const path = await backupTableDDL(connId, schema, editTable);
            message.info({ content: `原结构已备份：${path}`, duration: 5 });
          } catch {
            message.warning("原结构备份失败，继续保存");
          }
        }

        // SQL 完全由后端按数据库类型生成；前端只提交结构化变更
        const res = await alterTable(
          connId,
          payload,
          localStorage.getItem("omni.currentDb") || undefined
        );

        if (isEdit && editTable) {
          await reload(editTable);
          setDroppedIdx([]);
          setDroppedFk([]);
          setDroppedCk([]);
          message.success(`结构已更新（${res.statements.length} 条语句）`);
        } else {
          message.success("建表成功");
          onSaved?.(tableName.trim());
        }
      } catch (e: any) {
        console.error(e);
        message.error(e?.response?.data?.error || (isEdit ? "修改失败" : "建表失败"));
      } finally {
        setSaving(false);
      }
    })();
  };
'''
s = s[:i] + NEW_SAVE + s[j:]

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
