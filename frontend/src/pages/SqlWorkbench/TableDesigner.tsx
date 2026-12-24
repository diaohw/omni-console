import { toastError } from "../../lib/toast";
import { getConnDb } from "../../lib/currentDb";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Plus, Minus, Save, KeyRound, Eye, ListOrdered, Link2, ShieldCheck } from "lucide-react";
import { App, Button, Input, Select } from "antd";
import {
  alterTable,
  backupTableDDL,
  execDatabase,
  listColumns,
  listIndexes,
  listForeignKeys,
  listChecks,
} from "../../api/database";
import type {
  CheckChange,
  ColumnChange,
  ColumnSpec,
  ForeignKeyChange,
  IndexChange,
  TableAlterReq,
} from "../../api/database";
import { useConnectionStore } from "../../stores/connectionStore";

interface ColumnDef {
  name: string;
  /** 来自服务端的原始字段名；为空表示本次新增的行（用于识别改名） */
  origName?: string;
  type: string;
  length: string;
  scale: string;
  nullable: boolean;
  primaryKey: boolean;
  defaultValue: string;
  comment: string;
}

interface IndexDef {
  name: string;
  columns: string;
  unique: boolean;
  /** 主键索引：随主键创建/删除，此处只读 */
  primary?: boolean;
  isNew?: boolean;
}

interface ForeignKeyDef {
  name: string;
  column: string;
  refTable: string;
  refColumn: string;
  isNew?: boolean;
}

interface CheckDef {
  name: string;
  expression: string;
  isNew?: boolean;
}

interface Props {
  connId: string;
  schema: string;
  editTable?: string;
  /** 新建表保存成功后回调（父组件切到编辑态 URL），调用方决定是否离开 */
  onSaved?: (tableName: string) => void;
}

const TYPE_OPTIONS = [
  "int",
  "bigint",
  "smallint",
  "tinyint",
  "varchar",
  "char",
  "text",
  "longtext",
  "decimal",
  "float",
  "double",
  "boolean",
  "date",
  "datetime",
  "timestamp",
  "time",
  "json",
  "jsonb",
  "uuid",
  "timestamptz",
  "serial",
  "bigserial",
  "bytea",
].map((t) => ({ label: t, value: t }));

/** ClickHouse 常用基础类型（Nullable 由「不是 null」控制；Decimal 用长度/小数点） */
const CLICKHOUSE_TYPE_OPTIONS = [
  "string",
  "int8",
  "int16",
  "int32",
  "int64",
  "int128",
  "int256",
  "uint8",
  "uint16",
  "uint32",
  "uint64",
  "uint128",
  "uint256",
  "float32",
  "float64",
  "decimal",
  "bool",
  "date",
  "date32",
  "datetime",
  "datetime64",
  "uuid",
  "array",
  "map",
  "tuple",
  "lowcardinality",
  "ipv4",
  "ipv6",
  "json",
].map((t) => ({ label: t, value: t }));


/** PostgreSQL / 达梦的 data_type 与下拉选项值的映射 */
const TYPE_ALIAS: Record<string, string> = {
  "character varying": "varchar",
  "character": "char",
  "integer": "int",
  "double precision": "double",
  "numeric": "decimal",
  "timestamp without time zone": "timestamp",
  "timestamp with time zone": "timestamptz",
  "time without time zone": "time",
  "time with time zone": "timetz",
  "boolean": "boolean",
  "bytea": "bytea",
  "jsonb": "json",
};

const LENGTH_TYPES = new Set([
  "varchar",
  "char",
  "decimal",
  "numeric",
  "varbinary",
  "binary",
]);

function parseType(raw: string): { type: string; length: string; scale: string } {
  const m = /^([a-zA-Z_ ]+?)\s*(?:\((\d+)(?:\s*,\s*(\d+))?\))?$/.exec(raw.trim());
  const src = (m ? m[1] : raw).trim().toLowerCase();
  // PG 的 data_type（character varying / timestamp without time zone …）归一为下拉选项值
  return {
    type: TYPE_ALIAS[src] ?? src,
    length: m?.[2] ?? "",
    scale: m?.[3] ?? "",
  };
}

/** ClickHouse 类型可能被 Nullable(...) / LowCardinality(...) 包裹，先剥掉再解析 */
function normalizeClickHouseType(raw: string): string {
  let t = raw.trim().replace(/^nullable\((.+)\)$/i, "$1").trim();
  t = t.replace(/^lowcardinality\((.+)\)$/i, "$1").trim();
  return t;
}

const emptyColumn = (type = "varchar", length = "255"): ColumnDef => ({
  name: "",
  type,
  length,
  scale: "",
  nullable: true,
  primaryKey: false,
  defaultValue: "",
  comment: "",
});

export default function TableDesigner({
  connId,
  schema,
  editTable,
  onSaved,
}: Props) {
  const isEdit = !!editTable;
  const { message, modal } = App.useApp();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const isClickHouse = conn?.type === "clickhouse";
  const isMySQL = conn?.type === "mysql";
  const typeOptions = isClickHouse ? CLICKHOUSE_TYPE_OPTIONS : TYPE_OPTIONS;

  const [tableName, setTableName] = useState(editTable || "");
  const [columns, setColumns] = useState<ColumnDef[]>([]);
  const [originals, setOriginals] = useState<ColumnDef[]>([]);
  const [indexes, setIndexes] = useState<IndexDef[]>([]);
  const [fks, setFks] = useState<ForeignKeyDef[]>([]);
  const [checks, setChecks] = useState<CheckDef[]>([]);

  const [selected, setSelected] = useState(0);
  const [tab, setTab] = useState<"fields" | "indexes" | "fk" | "checks" | "preview">("fields");
  const [saving, setSaving] = useState(false);

  // 重新从服务端加载整个表结构，并把当前状态固化为新的「基线」
  const reload = useCallback(
    async (table: string) => {
      const [cols, ixList, fkList, ckList] = await Promise.all([
        listColumns(connId, schema, table).catch(() => []),
        listIndexes(connId, schema, table).catch(() => []),
        listForeignKeys(connId, schema, table).catch(() => []),
        listChecks(connId, schema, table).catch(() => []),
      ]);

      const defs: ColumnDef[] = cols.map((c) => {
        // 优先用后端返回的 length / scale（准确），回退到解析类型名
        const p = parseType(isClickHouse ? normalizeClickHouseType(c.dataType) : c.dataType);
        return {
          name: c.name,
          origName: c.name,
          type: p.type,
          length: c.length ? String(c.length) : p.length,
          scale: c.scale ? String(c.scale) : p.scale,
          nullable: c.nullable,
          primaryKey: c.primaryKey,
          defaultValue: c.default ?? "",
          comment: c.comment ?? "",
        };
      });

      setColumns(defs);
      setOriginals(defs);
      setIndexes(
        ixList.map((ix) => ({
          name: ix.name,
          columns: ix.columns.join(","),
          unique: ix.unique,
          primary: ix.primary,
        }))
      );
      setFks(
        fkList.map((fk) => ({
          name: fk.name,
          column: fk.column,
          refTable: fk.refTable,
          refColumn: fk.refColumn,
        }))
      );
      setChecks(ckList.map((c) => ({ name: c.name, expression: c.expression })));
      setSelected(0);
    },
    [connId, schema, isClickHouse]
  );

  useEffect(() => {
    if (!editTable) return;
    setTableName(editTable);
    void reload(editTable);
  }, [editTable, reload]);

  const qi = (n: string) => (isClickHouse ? `\`${n}\`` : `"${n}"`);
  const typeExpr = (c: ColumnDef) => {
    if (LENGTH_TYPES.has(c.type) && c.length) {
      return c.scale ? `${c.type}(${c.length},${c.scale})` : `${c.type}(${c.length})`;
    }
    return c.type;
  };
  const qualified = useMemo(
    () => (schema ? `${qi(schema)}.${qi(tableName || "new_table")}` : qi(tableName || "new_table")),
    [schema, tableName]
  );

  const ddl = useMemo(() => {
    const valid = columns.filter((c) => c.name.trim());
    if (!valid.length) return "-- 请先添加字段";

    const stmts: string[] = [];

    if (!isEdit) {
      const lines = valid.map((c) => {
        let s = `  ${qi(c.name)} ${typeExpr(c)}`;
        if (!c.nullable) s += " NOT NULL";
        if (c.defaultValue) s += ` DEFAULT ${c.defaultValue}`;
        return s;
      });
      const pks = valid.filter((c) => c.primaryKey).map((c) => qi(c.name));
      if (pks.length) lines.push(`  PRIMARY KEY (${pks.join(", ")})`);
      stmts.push(`CREATE TABLE ${qualified} (\n${lines.join(",\n")}\n);`);
    } else {
      const alters: string[] = [];
      const origByName = new Map(originals.map((c) => [c.name, c]));
      for (const c of valid) {
        const orig = origByName.get(c.name);
        if (!orig) {
          alters.push(`ADD COLUMN ${qi(c.name)} ${typeExpr(c)}${c.nullable ? "" : " NOT NULL"}`);
        } else if (typeExpr(orig) !== typeExpr(c) || orig.nullable !== c.nullable) {
          alters.push(`ALTER COLUMN ${qi(c.name)} TYPE ${typeExpr(c)}`);
          if (orig.nullable !== c.nullable) {
            alters.push(
              c.nullable
                ? `ALTER COLUMN ${qi(c.name)} DROP NOT NULL`
                : `ALTER COLUMN ${qi(c.name)} SET NOT NULL`
            );
          }
        }
      }
      for (const o of originals) {
        if (!valid.some((c) => c.name === o.name)) alters.push(`DROP COLUMN ${qi(o.name)}`);
      }

      // 主键变更：原主键与新主键集合不同 → 先删后加
      const origPKs = originals
        .filter((c) => c.primaryKey)
        .map((c) => c.name)
        .sort();
      const newPKs = valid
        .filter((c) => c.primaryKey)
        .map((c) => c.name)
        .sort();
      if (origPKs.join(",") !== newPKs.join(",")) {
        if (origPKs.length) {
          // 约束名优先取实际的主键索引名（PG 中索引名 = 约束名），
          // 避免手工命名过的主键（如 pk_xxx）导致 DROP 失败
          const pkName = indexes.find((ix) => ix.primary)?.name;
          alters.push(
            isMySQL
              ? "DROP PRIMARY KEY"
              : `DROP CONSTRAINT ${qi(pkName || `${tableName}_pkey`)}`
          );
        }
        if (newPKs.length) {
          alters.push(`ADD PRIMARY KEY (${newPKs.map(qi).join(", ")})`);
        }
      }

      stmts.push(
        alters.length ? `ALTER TABLE ${qualified}\n  ${alters.join(",\n  ")};` : "-- 无变更"
      );
    }

    // 索引（主键自动索引只读，永不生成 DDL）
    for (const ix of indexes) {
      if (!ix.isNew || ix.primary) continue;
      const cols = ix.columns
        .split(",")
        .map((c) => c.trim())
        .filter(Boolean)
        .map(qi)
        .join(", ");
      if (!ix.name.trim() || !cols) continue;
      stmts.push(
        `CREATE ${ix.unique ? "UNIQUE " : ""}INDEX ${qi(ix.name)} ON ${qualified} (${cols});`
      );
    }

    // 外键
    for (const fk of fks) {
      if (!fk.isNew) continue;
      if (!fk.name.trim() || !fk.column.trim() || !fk.refTable.trim() || !fk.refColumn.trim())
        continue;
      stmts.push(
        `ALTER TABLE ${qualified} ADD CONSTRAINT ${qi(fk.name)} FOREIGN KEY (${qi(fk.column)}) REFERENCES ${qi(fk.refTable)} (${qi(fk.refColumn)});`
      );
    }

    // 检查约束
    for (const ck of checks) {
      if (!ck.isNew) continue;
      if (!ck.name.trim() || !ck.expression.trim()) continue;
      stmts.push(
        `ALTER TABLE ${qualified} ADD CONSTRAINT ${qi(ck.name)} CHECK (${ck.expression});`
      );
    }

    return stmts.join("\n\n");
  }, [columns, qualified, isEdit, originals, indexes, fks, checks, isMySQL, tableName]);

  const update = (i: number, patch: Partial<ColumnDef>) =>
    setColumns((s) => s.map((c, idx) => (idx === i ? { ...c, ...patch } : c)));

  const addColumn = () => {
    setColumns((s) => [
      ...s,
      emptyColumn(isClickHouse ? "string" : "varchar", isClickHouse ? "" : "255"),
    ]);
    setSelected(columns.length);
    setTab("fields");
  };

  const removeSelected = () => {
    if (!columns.length) return;
    setColumns((s) => s.filter((_, i) => i !== selected));
    setSelected((i) => Math.max(0, i - 1));
  };

  // 索引 / 外键 / 检查：当前选中行 + 增删（工具栏按 tab 切换）
  const [selIdx, setSelIdx] = useState(0);
  // 已删除的「已有对象」名称（保存时提交 DROP）
  const [droppedIdx, setDroppedIdx] = useState<string[]>([]);
  const [droppedFk, setDroppedFk] = useState<string[]>([]);
  const [droppedCk, setDroppedCk] = useState<string[]>([]);
  const [selFk, setSelFk] = useState(0);
  const [selCk, setSelCk] = useState(0);

  const addIndex = () => {
    setIndexes((s) => [...s, { name: "", columns: "", unique: false, isNew: true }]);
    setSelIdx(indexes.length);
  };
  const removeSelectedIndex = () => {
    const target = indexes[selIdx];
    if (!target) return message.warning("请先选择一个索引");
    if (target.primary) return message.warning("主键索引不可删除，请在「字段」tab 调整主键");
    if (!target.isNew) setDroppedIdx((prev) => [...prev, target.name]);
    setIndexes((s) => s.filter((_, i) => i !== selIdx));
    setSelIdx(0);
  };

  const addFk = () => {
    setFks((s) => [...s, { name: "", column: "", refTable: "", refColumn: "", isNew: true }]);
    setSelFk(fks.length);
  };
  const removeSelectedFk = () => {
    const fk = fks[selFk];
    if (!fk) return message.warning("请先选择一个外键");
    if (!fk.isNew) setDroppedFk((prev) => [...prev, fk.name]);
    setFks((s) => s.filter((_, i) => i !== selFk));
    setSelFk(0);
  };

  const addCheck = () => {
    setChecks((s) => [...s, { name: "", expression: "", isNew: true }]);
    setSelCk(checks.length);
  };
  const removeSelectedCheck = () => {
    const ck = checks[selCk];
    if (!ck) return message.warning("请先选择一个检查约束");
    if (!ck.isNew) setDroppedCk((prev) => [...prev, ck.name]);
    setChecks((s) => s.filter((_, i) => i !== selCk));
    setSelCk(0);
  };

  const save = () => {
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

    // ---- 字段：按行序生成 add / modify / drop ----
    const columnChanges: ColumnChange[] = [];
    if (!isEdit) {
      valid.forEach((c, i) => columnChanges.push({ index: i, action: "add", ...spec(c) }));
    } else {
      const orig = new Map(originals.map((o) => [o.name, o]));
      const matchOrig = (c: ColumnDef) => (c.origName ? orig.get(c.origName) : orig.get(c.name));

      valid.forEach((c, i) => {
        const o = matchOrig(c);
        if (!o) {
          columnChanges.push({ index: i, action: "add", ...spec(c) });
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
          columnChanges.push({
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
          columnChanges.push({ index: valid.length + i, action: "drop", name: o.name });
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
      columns: columnChanges,
      indexes: indexes_,
      foreignKeys,
      checks: checks_,
      triggers: [],
    };

    // 前置校验：已有数据的表新增 NOT NULL 列必须有默认值（PG / 达梦 / ClickHouse 无法为历史行填 NULL）
    if (isEdit && !isMySQL) {
      const bad = columnChanges.find(
        (c) => c.action === "add" && !c.nullable && (c.default === null || c.default === undefined || c.default === "")
      );
      if (bad) {
        modal.warning({
          title: "无法新增非空字段",
          width: 600,
          okText: "知道了",
          content: (
            <div className="space-y-2 text-sm">
              <p>
                字段 <code className="font-mono font-semibold">{bad.name}</code>{" "}
                勾选了「不是 null」，但未指定默认值。
              </p>
              <p className="text-xs text-content-muted">
                 表中已有数据时，PostgreSQL / 达梦 / ClickHouse 无法为历史行填充 NULL，会直接报错（如 PG 的 23502 NOT NULL 冲突）。
                请二选一：
              </p>
              <ul className="list-disc space-y-1 pl-5 text-xs text-content-muted">
                <li>
                  在下方「默认」里填一个值（如 <code className="font-mono">''</code>、
                  <code className="mx-1 font-mono">0</code>、<code className="font-mono">now()</code>）
                </li>
                <li>
                  取消勾选「不是 null」，保存后再回填数据、最后改为非空
                </li>
              </ul>
            </div>
          ),
        });
        return;
      }
    }

    const count =
      columnChanges.length + indexes_.length + foreignKeys.length + checks_.length;

    if (count === 0) return message.warning("无有效变更");

    setSaving(true);
    void (async () => {
      try {
        // 备份与 SQL 生成都在后端完成（执行前自动备份原结构）
        const res = await alterTable(
          connId,
          payload,
          getConnDb(connId) || undefined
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
        toastError(e);
        const raw = e?.response?.data?.error ?? e?.message;
        const detail =
          typeof raw === "string" && raw.trim()
            ? raw
            : isEdit
              ? "修改失败"
              : "建表失败";

        // 数据库异常用弹窗：内容可长时间阅读、可选中复制
        modal.error({
          title: isEdit ? "表结构修改失败" : "建表失败",
          width: 760,
          okText: "知道了",
          content: (
            <div className="space-y-2">
              <pre className="max-h-[52vh] overflow-auto whitespace-pre-wrap break-all rounded-md border border-line bg-surface p-2 font-mono text-xs leading-relaxed text-content">
                {detail}
              </pre>
              <p className="text-xs text-content-faint">
                数据库拒绝了本次变更，表结构未被修改。可选中上方文本复制；修正后重新保存。
              </p>
            </div>
          ),
        });
      } finally {
        setSaving(false);
      }
    })();
  };

  const cur = columns[selected];

  const cellInput =
    "w-full rounded border border-transparent bg-transparent px-1 py-0.5 font-mono text-content outline-none hover:border-line focus:border-primary focus:bg-surface";

  const TABS = [
    { key: "fields" as const, label: "字段", icon: null },
    { key: "indexes" as const, label: "索引", icon: <ListOrdered className="h-3.5 w-3.5" /> },
    { key: "fk" as const, label: "外键", icon: <Link2 className="h-3.5 w-3.5" /> },
    { key: "checks" as const, label: "检查", icon: <ShieldCheck className="h-3.5 w-3.5" /> },
    { key: "preview" as const, label: "SQL 预览", icon: <Eye className="h-3.5 w-3.5" /> },
  ];

  return (
    <div className="flex h-full flex-col">
      {/* 工具栏（操作按钮随 Tab 切换） */}
      <div className="flex items-center gap-1 border-b border-line pb-2">
        <Button
          size="small"
          type="primary"
          icon={<Save className="h-3.5 w-3.5" />}
          loading={saving}
          onClick={save}
        >
          保存
        </Button>
        <span className="mx-1 h-4 w-px bg-line" />

        {tab === "fields" && (
          <>
            <Button
              size="small"
              variant="outlined"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={addColumn}
            >
              添加字段
            </Button>
            <Button
              size="small"
              variant="outlined"
              disabled={!columns.length}
              icon={<Minus className="h-3.5 w-3.5" />}
              onClick={removeSelected}
            >
              删除字段
            </Button>
          </>
        )}

        {tab === "indexes" && (
          <>
            <Button
              size="small"
              variant="outlined"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={addIndex}
            >
              添加索引
            </Button>
            <Button
              size="small"
              variant="outlined"
              disabled={!indexes.length}
              icon={<Minus className="h-3.5 w-3.5" />}
              onClick={removeSelectedIndex}
            >
              删除索引
            </Button>
          </>
        )}

        {tab === "fk" && (
          <>
            <Button
              size="small"
              variant="outlined"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={addFk}
            >
              添加外键
            </Button>
            <Button
              size="small"
              variant="outlined"
              disabled={!fks.length}
              icon={<Minus className="h-3.5 w-3.5" />}
              onClick={removeSelectedFk}
            >
              删除外键
            </Button>
          </>
        )}

        {tab === "checks" && (
          <>
            <Button
              size="small"
              variant="outlined"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={addCheck}
            >
              添加检查
            </Button>
            <Button
              size="small"
              variant="outlined"
              disabled={!checks.length}
              icon={<Minus className="h-3.5 w-3.5" />}
              onClick={removeSelectedCheck}
            >
              删除检查
            </Button>
          </>
        )}

        {tab === "preview" && (
          <span className="text-xs text-content-faint">SQL 预览只读，切换到其它 Tab 编辑</span>
        )}

        {/* 仅新建时输入表名；编辑态表名已在顶部标题显示 */}
        {!isEdit && (
          <>
            <span className="mx-1 h-4 w-px bg-line" />
            <span className="text-xs text-content-muted">表名</span>
            <Input
              size="small"
              value={tableName}
              onChange={(e) => setTableName(e.target.value)}
              placeholder="新表名"
              style={{ width: 200 }}
            />
          </>
        )}
      </div>

      {/* Tab */}
      <div className="flex items-center gap-1 border-b border-line pt-1.5">
        {TABS.map((t) => (
          <button
            key={t.key}
            type="button"
            onClick={() => setTab(t.key)}
            className={`flex cursor-pointer items-center gap-1 rounded-t-md px-3 py-1.5 text-xs transition-colors ${
              tab === t.key
                ? "border-b-2 border-primary bg-surface text-content"
                : "text-content-muted hover:bg-surface-raised hover:text-content"
            }`}
          >
            {t.icon}
            {t.label}
          </button>
        ))}
      </div>

      <div className="min-h-0 flex-1 overflow-auto">
        {/* 字段 */}
        {tab === "fields" && (
          <>
            <table className="w-full border-collapse text-sm">
              <thead className="sticky top-0 z-10 bg-surface-panel">
                <tr className="text-left text-xs text-content-muted">
                  <th className="w-8 border-b border-r border-line px-2 py-1.5">#</th>
                  <th className="border-b border-r border-line px-2 py-1.5">名称</th>
                  <th className="w-32 border-b border-r border-line px-2 py-1.5">类型</th>
                  <th className="w-20 border-b border-r border-line px-2 py-1.5">长度</th>
                  <th className="w-16 border-b border-r border-line px-2 py-1.5">小数点</th>
                  <th className="w-20 border-b border-r border-line px-2 py-1.5 text-center">不是 null</th>
                  <th className="w-12 border-b border-r border-line px-2 py-1.5 text-center">键</th>
                  <th className="border-b border-line px-2 py-1.5">注释</th>
                </tr>
              </thead>
              <tbody>
                {columns.map((c, i) => (
                  <tr
                    key={i}
                    onClick={() => setSelected(i)}
                    className={`cursor-pointer transition-colors ${
                      i === selected ? "bg-primary-subtle" : "hover:bg-surface-raised"
                    }`}
                  >
                    <td className="border-b border-r border-line-subtle px-2 py-0.5 text-center font-mono text-xs text-content-faint">
                      {i + 1}
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <input
                        value={c.name}
                        onChange={(e) => update(i, { name: e.target.value })}
                        placeholder="字段名"
                        className={cellInput}
                      />
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <Select
                        size="small"
                        value={c.type}
                        options={
                          typeOptions.some((o) => o.value === c.type)
                            ? typeOptions
                            : [{ label: c.type, value: c.type }, ...typeOptions]
                        }
                        onChange={(v) => update(i, { type: v })}
                        style={{ width: "100%" }}
                        showSearch
                      />
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <input
                        value={c.length}
                        onChange={(e) => update(i, { length: e.target.value.replace(/\D/g, "") })}
                        placeholder="—"
                        className={`${cellInput} text-xs`}
                      />
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <input
                        value={c.scale}
                        onChange={(e) => update(i, { scale: e.target.value.replace(/\D/g, "") })}
                        placeholder="—"
                        className={`${cellInput} text-xs`}
                      />
                    </td>
                    <td className="border-b border-r border-line-subtle px-2 py-0.5 text-center">
                      <input
                        type="checkbox"
                        checked={!c.nullable}
                        onChange={(e) => update(i, { nullable: !e.target.checked })}
                        className="cursor-pointer accent-primary"
                      />
                    </td>
                    <td
                      className="cursor-pointer border-b border-r border-line-subtle px-2 py-0.5 text-center hover:bg-warning/10"
                      title={c.primaryKey ? "点击取消主键" : "点击设为主键"}
                      onClick={(e) => {
                        e.stopPropagation();
                        update(i, { primaryKey: !c.primaryKey, nullable: !c.primaryKey ? false : c.nullable });
                      }}
                    >
                      {c.primaryKey ? (
                        <KeyRound className="mx-auto h-3.5 w-3.5 text-warning" />
                      ) : (
                        <span className="text-content-faint">—</span>
                      )}
                    </td>
                    <td className="border-b border-line-subtle px-1 py-0.5">
                      <input
                        value={c.comment}
                        onChange={(e) => update(i, { comment: e.target.value })}
                        className={`${cellInput} text-xs`}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {columns.length === 0 && (
              <div className="flex h-32 items-center justify-center text-sm text-content-faint">
                点击工具栏「添加字段」开始设计
              </div>
            )}
          </>
        )}

        {/* 索引 */}
        {tab === "indexes" && (
          <div className="p-2">
            <div className="mb-2 flex items-center gap-2">
              <span className="text-xs text-content-faint">
                点击行选中后可用工具栏「删除索引」；多个字段用英文逗号分隔
              </span>
            </div>
            {indexes.some((ix) => ix.primary) && (
              <p className="mb-2 text-[11px] text-content-faint">
                PRIMARY 是主键自动创建的索引，只读；主键请在「字段」tab 中增删。
              </p>
            )}
            <table className="w-full border-collapse text-sm">
              <thead>
                <tr className="text-left text-xs text-content-muted">
                  <th className="w-8 border-b border-r border-line px-2 py-1.5">#</th>
                  <th className="border-b border-r border-line px-2 py-1.5">索引名</th>
                  <th className="border-b border-r border-line px-2 py-1.5">字段</th>
                  <th className="w-24 border-b border-r border-line px-2 py-1.5 text-center">唯一</th>
                  <th className="w-16 border-b border-line px-2 py-1.5 text-center">操作</th>
                </tr>
              </thead>
              <tbody>
                {indexes.map((ix, i) => (
                  <tr
                    key={i}
                    onClick={() => setSelIdx(i)}
                    className={`cursor-pointer ${
                      ix.primary
                        ? "bg-warning/5"
                        : i === selIdx
                          ? "bg-primary-subtle"
                          : "hover:bg-surface-raised"
                    }`}
                    title={ix.primary ? "主键索引：请在「字段」tab 中增删主键" : undefined}
                  >
                    <td className="border-b border-r border-line-subtle px-2 py-0.5 text-center font-mono text-xs text-content-faint">
                      {i + 1}
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <div className="flex items-center gap-1">
                        <input
                          value={ix.name}
                          readOnly={ix.primary}
                          onChange={(e) =>
                            setIndexes((s) =>
                              s.map((x, idx) => (idx === i ? { ...x, name: e.target.value } : x))
                            )
                          }
                          placeholder="idx_name"
                          className={`${cellInput} ${ix.primary ? "cursor-not-allowed opacity-70" : ""}`}
                        />
                        {ix.primary && (
                          <span className="shrink-0 rounded bg-warning/15 px-1 py-0.5 text-[10px] font-medium text-warning">
                            PRIMARY
                          </span>
                        )}
                      </div>
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <input
                        value={ix.columns}
                        readOnly={ix.primary}
                        onChange={(e) =>
                          setIndexes((s) =>
                            s.map((x, idx) => (idx === i ? { ...x, columns: e.target.value } : x))
                          )
                        }
                        placeholder="col1,col2"
                        className={`${cellInput} ${ix.primary ? "cursor-not-allowed opacity-70" : ""}`}
                      />
                    </td>
                    <td className="border-b border-r border-line-subtle px-2 py-0.5 text-center">
                      <input
                        type="checkbox"
                        checked={ix.unique}
                        disabled={ix.primary}
                        onChange={(e) =>
                          setIndexes((s) =>
                            s.map((x, idx) => (idx === i ? { ...x, unique: e.target.checked } : x))
                          )
                        }
                        className={ix.primary ? "accent-primary" : "cursor-pointer accent-primary"}
                      />
                    </td>
                    <td className="border-b border-line-subtle px-2 py-0.5 text-center">
                      {ix.primary ? (
                        <span className="text-[10px] text-content-faint">—</span>
                      ) : (
                        <button
                          type="button"
                          onClick={() => setIndexes((s) => s.filter((_, idx) => idx !== i))}
                          className="cursor-pointer text-content-faint hover:text-danger"
                        >
                          <Minus className="h-3.5 w-3.5" />
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {indexes.length === 0 && (
              <p className="py-6 text-center text-xs text-content-faint">暂无索引</p>
            )}
          </div>
        )}

        {/* 外键 */}
        {tab === "fk" && (
          <div className="p-2">
            <div className="mb-2 flex items-center gap-2">
              <span className="text-xs text-content-faint">
                点击行选中后可用工具栏「删除外键」
              </span>
            </div>
            <table className="w-full border-collapse text-sm">
              <thead>
                <tr className="text-left text-xs text-content-muted">
                  <th className="w-8 border-b border-r border-line px-2 py-1.5">#</th>
                  <th className="border-b border-r border-line px-2 py-1.5">约束名</th>
                  <th className="border-b border-r border-line px-2 py-1.5">本表字段</th>
                  <th className="border-b border-r border-line px-2 py-1.5">引用表</th>
                  <th className="border-b border-r border-line px-2 py-1.5">引用字段</th>
                  <th className="w-16 border-b border-line px-2 py-1.5 text-center">操作</th>
                </tr>
              </thead>
              <tbody>
                {fks.map((fk, i) => (
                  <tr
                    key={i}
                    onClick={() => setSelFk(i)}
                    className={`cursor-pointer ${
                      i === selFk ? "bg-primary-subtle" : "hover:bg-surface-raised"
                    }`}
                  >
                    <td className="border-b border-r border-line-subtle px-2 py-0.5 text-center font-mono text-xs text-content-faint">
                      {i + 1}
                    </td>
                    {(["name", "column", "refTable", "refColumn"] as const).map((field) => (
                      <td key={field} className="border-b border-r border-line-subtle px-1 py-0.5">
                        <input
                          value={fk[field]}
                          onChange={(e) =>
                            setFks((s) =>
                              s.map((x, idx) =>
                                idx === i ? { ...x, [field]: e.target.value } : x
                              )
                            )
                          }
                          placeholder={
                            field === "name"
                              ? "fk_name"
                              : field === "column"
                                ? "本表字段"
                                : field === "refTable"
                                  ? "users"
                                  : "id"
                          }
                          className={cellInput}
                        />
                      </td>
                    ))}
                    <td className="border-b border-line-subtle px-2 py-0.5 text-center">
                      <button
                        type="button"
                        onClick={() => setFks((s) => s.filter((_, idx) => idx !== i))}
                        className="cursor-pointer text-content-faint hover:text-danger"
                      >
                        <Minus className="h-3.5 w-3.5" />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {fks.length === 0 && (
              <p className="py-6 text-center text-xs text-content-faint">暂无外键</p>
            )}
          </div>
        )}

        {/* 检查 */}
        {tab === "checks" && (
          <div className="p-2">
            <div className="mb-2 flex items-center gap-2">
              <span className="text-xs text-content-faint">
                点击行选中后可用工具栏「删除检查」
              </span>
            </div>
            <table className="w-full border-collapse text-sm">
              <thead>
                <tr className="text-left text-xs text-content-muted">
                  <th className="w-8 border-b border-r border-line px-2 py-1.5">#</th>
                  <th className="w-56 border-b border-r border-line px-2 py-1.5">约束名</th>
                  <th className="border-b border-r border-line px-2 py-1.5">表达式</th>
                  <th className="w-16 border-b border-line px-2 py-1.5 text-center">操作</th>
                </tr>
              </thead>
              <tbody>
                {checks.map((ck, i) => (
                  <tr
                    key={i}
                    onClick={() => setSelCk(i)}
                    className={`cursor-pointer ${
                      i === selCk ? "bg-primary-subtle" : "hover:bg-surface-raised"
                    }`}
                  >
                    <td className="border-b border-r border-line-subtle px-2 py-0.5 text-center font-mono text-xs text-content-faint">
                      {i + 1}
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <input
                        value={ck.name}
                        onChange={(e) =>
                          setChecks((s) =>
                            s.map((x, idx) => (idx === i ? { ...x, name: e.target.value } : x))
                          )
                        }
                        placeholder="ck_name"
                        className={cellInput}
                      />
                    </td>
                    <td className="border-b border-r border-line-subtle px-1 py-0.5">
                      <input
                        value={ck.expression}
                        onChange={(e) =>
                          setChecks((s) =>
                            s.map((x, idx) =>
                              idx === i ? { ...x, expression: e.target.value } : x
                            )
                          )
                        }
                        placeholder="age > 0"
                        className={cellInput}
                      />
                    </td>
                    <td className="border-b border-line-subtle px-2 py-0.5 text-center">
                      <button
                        type="button"
                        onClick={() => setChecks((s) => s.filter((_, idx) => idx !== i))}
                        className="cursor-pointer text-content-faint hover:text-danger"
                      >
                        <Minus className="h-3.5 w-3.5" />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {checks.length === 0 && (
              <p className="py-6 text-center text-xs text-content-faint">暂无检查约束</p>
            )}
          </div>
        )}

        {/* SQL 预览 */}
        {tab === "preview" && (
          <div className="p-3">
            <pre className="whitespace-pre-wrap rounded-md border border-line bg-surface p-3 font-mono text-xs text-content">
              {ddl}
            </pre>
          </div>
        )}
      </div>

      {/* 选中字段属性 */}
      {tab === "fields" && cur && (
        <div className="shrink-0 space-y-1.5 border-t border-line pt-2 text-sm">
          <div className="flex items-center gap-2">
            <span className="w-24 shrink-0 text-right text-xs text-content-muted">默认</span>
            <Input
              size="small"
              value={cur.defaultValue}
              onChange={(e) => update(selected, { defaultValue: e.target.value })}
              placeholder="如 0 / '' / now() / NULL"
              style={{ width: 320 }}
            />
            <span className="text-xs text-content-faint">
              当前字段：<code className="font-mono">{cur.name || "(未命名)"}</code>
            </span>
          </div>
          <div className="flex items-center gap-2">
            <span className="w-24 shrink-0 text-right text-xs text-content-muted">注释</span>
            <Input
              size="small"
              value={cur.comment}
              onChange={(e) => update(selected, { comment: e.target.value })}
              placeholder="字段说明"
              style={{ width: 480 }}
            />
          </div>
        </div>
      )}
    </div>
  );
}
