import type { ReactNode } from "react";
import { AutoComplete, Button, Input, Segmented, Select, Tooltip } from "antd";
import { AlertTriangle, Filter, ListTree, Plus, Search, SlidersHorizontal, X } from "lucide-react";

/**
 * MongoDB 条件构建器：和 ES 工作台同一套交互（一行一条条件、行首切且/或、可收起），
 * 只是把条件翻成 Mongo 的 filter JSON，而不是 ES 的 DSL。
 */

export type MongoOp =
  | "eq"
  | "ne"
  | "in"
  | "nin"
  | "like"
  | "prefix"
  | "regex"
  | "gt"
  | "gte"
  | "lt"
  | "lte"
  | "exists"
  | "nexists"
  | "arrayContains";

export type MongoCondRow = { key: number; field: string; op: MongoOp; value: string };

export const MONGO_OPS: { value: MongoOp; label: string }[] = [
  { value: "eq", label: "等于" },
  { value: "ne", label: "不等于" },
  { value: "in", label: "在列表中" },
  { value: "nin", label: "不在列表中" },
  { value: "like", label: "包含" },
  { value: "prefix", label: "前缀是" },
  { value: "regex", label: "正则匹配" },
  { value: "gt", label: "大于" },
  { value: "gte", label: "大于等于" },
  { value: "lt", label: "小于" },
  { value: "lte", label: "小于等于" },
  { value: "exists", label: "字段存在" },
  { value: "nexists", label: "字段不存在" },
  { value: "arrayContains", label: "数组含" },
];

/** 收起时的一行摘要，用符号省地方 */
const OP_SYMBOL: Record<MongoOp, string> = {
  eq: "=",
  ne: "≠",
  in: "∈",
  nin: "∉",
  like: "~",
  prefix: "^",
  regex: "≈",
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
  exists: "存在",
  nexists: "不存在",
  arrayContains: "含",
};

let rowSeq = 1;
export const emptyCondRow = (): MongoCondRow => ({
  key: rowSeq++,
  field: "",
  op: "eq",
  value: "",
});

/** 值按字面量解释：数字/布尔/null 走原生类型，{...} [...] 当 BSON 片段，其余是字符串 */
export function parseMongoValue(raw: string): unknown {
  const s = raw.trim();
  if (!s) return "";
  if (s === "null") return null;
  if (s === "true") return true;
  if (s === "false") return false;
  if (/^-?\d+(\.\d+)?$/.test(s)) return Number(s);
  if (s[0] === "{" || s[0] === "[") {
    try {
      return JSON.parse(s);
    } catch {
      return s;
    }
  }
  return s;
}

/** 数字/布尔字段才能比较大小，字符串字段在这里会被原样传下去，让 Mongo 自己报错 */
function cmpValue(raw: string): unknown {
  return parseMongoValue(raw);
}

/** 空格/逗号分隔＝多值（用于 in / nin），双引号包住＝单个带空格的值 */
export function splitMongoVals(v: string): string[] {
  const s = v.trim();
  if (!s) return [];
  if (s.length >= 2 && s.startsWith('"') && s.endsWith('"')) return [s.slice(1, -1).trim()];
  // 直接粘 {"$in":["a","b"]} 这种片段时不要拆
  if (s[0] === "{" || s[0] === "[") return [s];
  const parts = s
    .split(/[\s,，、]+/)
    .map((t) => t.replace(/^['"()[\]]+|['"()[\]]+$/g, ""))
    .filter(Boolean);
  if (parts.length <= 1 || parts.length > 64) return [s];
  return parts;
}

function escapeRe(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** 条件行 → Mongo filter 对象；多条时用 $and/$or 包一层，避免同名字段互相覆盖 */
export function buildMongoFilter(
  rows: MongoCondRow[],
  logic: "and" | "or"
): Record<string, unknown> {
  const parts: Record<string, unknown>[] = [];
  rows.forEach((r) => {
    const field = r.field.trim();
    if (!field) return;
    switch (r.op) {
      case "eq":
        parts.push({ [field]: parseMongoValue(r.value) });
        break;
      case "ne":
        parts.push({ [field]: { $ne: parseMongoValue(r.value) } });
        break;
      case "in":
        parts.push({ [field]: { $in: splitMongoVals(r.value).map(parseMongoValue) } });
        break;
      case "nin":
        parts.push({ [field]: { $nin: splitMongoVals(r.value).map(parseMongoValue) } });
        break;
      case "like":
        parts.push({ [field]: { $regex: escapeRe(r.value), $options: "i" } });
        break;
      case "prefix":
        parts.push({ [field]: { $regex: `^${escapeRe(r.value)}`, $options: "i" } });
        break;
      case "regex":
        parts.push({ [field]: { $regex: r.value, $options: "i" } });
        break;
      case "gt":
        parts.push({ [field]: { $gt: cmpValue(r.value) } });
        break;
      case "gte":
        parts.push({ [field]: { $gte: cmpValue(r.value) } });
        break;
      case "lt":
        parts.push({ [field]: { $lt: cmpValue(r.value) } });
        break;
      case "lte":
        parts.push({ [field]: { $lte: cmpValue(r.value) } });
        break;
      case "exists":
        parts.push({ [field]: { $exists: true } });
        break;
      case "nexists":
        parts.push({ [field]: { $exists: false } });
        break;
      case "arrayContains":
        parts.push({ [field]: parseMongoValue(r.value) });
        break;
    }
  });
  if (parts.length === 0) return {};
  if (parts.length === 1) return parts[0];
  return logic === "and" ? { $and: parts } : { $or: parts };
}

export function condSummary(rows: MongoCondRow[], logic: "and" | "or"): string {
  return rows
    .filter((r) => r.field.trim())
    .map((r) => {
      if (r.op === "exists" || r.op === "nexists") return `${r.field} ${OP_SYMBOL[r.op]}`;
      if (r.op === "in" || r.op === "nin") {
        const vals = splitMongoVals(r.value);
        return `${r.field} ${OP_SYMBOL[r.op]} {${vals.join(", ")}}`;
      }
      return `${r.field} ${OP_SYMBOL[r.op]} ${r.value}`;
    })
    .join(logic === "and" ? " 且 " : " 或 ");
}

export default function MongoCondBuilder({
  rows,
  logic,
  fieldTypes,
  mode,
  collapsed,
  running,
  onRowsChange,
  onLogicChange,
  onModeChange,
  onCollapsedChange,
  onRun,
  onClear,
  disabled = false,
  extra,
}: {
  rows: MongoCondRow[];
  logic: "and" | "or";
  /** 字段 → 类型，来自已查到的文档，用于联想与类型提示 */
  fieldTypes: Record<string, string>;
  mode: "cond" | "json";
  collapsed: boolean;
  running: boolean;
  onRowsChange: (next: MongoCondRow[]) => void;
  onLogicChange: (v: "and" | "or") => void;
  onModeChange: (v: "cond" | "json") => void;
  onCollapsedChange: (v: boolean) => void;
  onRun: () => void;
  onClear: () => void;
  /** 没选集合时禁用查询 */
  disabled?: boolean;
  /** 右侧附加按钮（结果视图切换、插入文档等），排在模式切换之前 */
  extra?: ReactNode;
}) {
  const summary = condSummary(rows, logic);
  const patchRow = (key: number, patch: Partial<MongoCondRow>) =>
    onRowsChange(rows.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  const removeRow = (key: number) =>
    onRowsChange(rows.length === 1 ? [emptyCondRow()] : rows.filter((r) => r.key !== key));

  const modeSwitch = (
    <Tooltip title="条件表单适合常规过滤；JSON 模式可手写任意 filter（$expr、$elemMatch 等）">
      <Segmented
        size="small"
        value={mode}
        onChange={(v) => onModeChange(v as "cond" | "json")}
        options={[
          { value: "cond", icon: <Filter className="h-3.5 w-3.5" />, title: "条件" },
          { value: "json", icon: <ListTree className="h-3.5 w-3.5" />, title: "JSON" },
        ]}
      />
    </Tooltip>
  );

  // JSON 模式：条件栏只留一行说明，编辑器由工作台自己渲染
  if (mode === "json") {
    return (
      <div className="flex shrink-0 items-center gap-2 border-b border-line bg-surface-panel px-3 py-1.5">
        <SlidersHorizontal className="h-3.5 w-3.5 shrink-0 text-content-faint" />
        <span className="max-w-[38%] min-w-0 truncate text-[11px] text-content-muted">
          手写 filter JSON（支持 $expr、$elemMatch 等任意写法）
        </span>
        {extra}
        {modeSwitch}
      </div>
    );
  }

  return (
    <div
      className={`flex shrink-0 flex-col border-b border-line bg-surface-panel px-3 ${
        collapsed ? "py-1.5" : "py-2"
      }`}
    >
      {/* 收起只藏条件行，下面那排按钮原样不动，避免点一下界面整块跳位 */}
      {!collapsed && (
        <div className="max-h-[38vh] space-y-1.5 overflow-auto">
        {rows.map((r, i) => (
          <div key={r.key} className="flex flex-wrap items-center gap-1.5">
            {i === 0 ? (
              <span className="w-9 shrink-0 text-right text-[11px] text-content-faint">条件</span>
            ) : (
              <Tooltip title="点击切换条件之间的关系：且 / 或">
                <button
                  type="button"
                  onClick={() => onLogicChange(logic === "and" ? "or" : "and")}
                  className="w-9 shrink-0 cursor-pointer rounded text-right text-[11px] text-content-faint hover:text-content"
                >
                  {logic === "and" ? "且" : "或"}
                </button>
              </Tooltip>
            )}
            <AutoComplete
              size="small"
              className="w-40"
              value={r.field}
              onChange={(v) => patchRow(r.key, { field: v })}
              options={Object.keys(fieldTypes).map((f) => ({
                value: f,
                label: (
                  <span className="flex items-center justify-between gap-3">
                    <span>{f}</span>
                    <span className="text-[10px] text-content-faint">{fieldTypes[f]}</span>
                  </span>
                ),
              }))}
              placeholder="字段名"
              filterOption={(input, option) =>
                String(option?.value ?? "")
                  .toLowerCase()
                  .includes(input.toLowerCase())
              }
            />
            <Select
              size="small"
              className="w-24"
              value={r.op}
              onChange={(v) => patchRow(r.key, { op: v as MongoOp })}
              options={MONGO_OPS}
            />
            <Input
              size="small"
              className="min-w-[120px] flex-1"
              value={r.value}
              disabled={r.op === "exists" || r.op === "nexists"}
              placeholder={
                r.op === "exists" || r.op === "nexists"
                  ? "该操作无需填值"
                  : r.op === "in" || r.op === "nin"
                    ? "值，空格或逗号分隔多个"
                    : r.op === "regex"
                      ? "正则，如 ^web-0[12]$"
                      : "值"
              }
              onChange={(e) => patchRow(r.key, { value: e.target.value })}
              onPressEnter={onRun}
            />
            {(r.op === "gt" || r.op === "gte" || r.op === "lt" || r.op === "lte") &&
              fieldTypes[r.field.trim()] === "string" && (
                <Tooltip title="该字段是字符串，比较按字符串字典序；数字字段才按大小比较">
                  <span className="shrink-0 cursor-help text-warning">
                    <AlertTriangle className="h-3.5 w-3.5" />
                  </span>
                </Tooltip>
              )}
            <Tooltip title="删除该条件">
              <button
                type="button"
                onClick={() => removeRow(r.key)}
                className="cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-content"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </Tooltip>
          </div>
        ))}
        </div>
      )}
      <div
        className={`flex flex-wrap items-center gap-2 ${
          collapsed ? "" : "border-t border-line-subtle pt-2"
        }`}
      >
        <Button
          size="small"
          icon={<Plus className="h-3.5 w-3.5" />}
          onClick={() => onRowsChange([...rows, emptyCondRow()])}
        >
          添加条件
        </Button>
        {collapsed ? (
          <span
            className="max-w-[38%] min-w-0 truncate text-[11px] text-content-muted"
            title={`${summary || "未设条件，查询全部文档"}\nfilter: ${JSON.stringify(
              buildMongoFilter(rows, logic)
            )}`}
          >
            {summary || "未设条件，查询全部文档"}
          </span>
        ) : (
          <span className="text-[11px] text-content-faint">
            多条件之间按「{logic === "and" ? "且" : "或"}」组合，点行首切换
          </span>
        )}
        <Button size="small" onClick={onClear}>
          清空条件
        </Button>
        <Button
          size="small"
          type="text"
          onClick={() => onCollapsedChange(!collapsed)}
          title={collapsed ? "展开条件行" : "收起条件行，把高度让给结果表"}
        >
          {collapsed ? "展开条件" : "收起条件"}
        </Button>
        <div className="ml-auto flex items-center gap-2">
          {extra}
          {modeSwitch}
          <Button
            size="small"
            type="primary"
            icon={<Search className="h-3.5 w-3.5" />}
            loading={running}
            disabled={disabled}
            onClick={onRun}
          >
            查询
          </Button>
        </div>
      </div>
    </div>
  );
}
