import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Editor from "@monaco-editor/react";
import { App, AutoComplete, Button, Checkbox, Input, Modal, Select, Tooltip } from "antd";
import {
  AlertTriangle,
  ChevronLeft,
  ChevronRight,
  Copy,
  MoveHorizontal,
  Pencil,
  Plus,
  Search,
  SlidersHorizontal,
  Trash2,
  X,
} from "lucide-react";
import { toastError } from "../../lib/toast";
import { useThemeStore } from "../../stores/themeStore";
import { onPrefChange, prefGet, PREF_KEYS, setPref } from "../../stores/prefsStore";
import {
  esDeleteDoc,
  esDeleteDocs,
  esIndexDoc,
  esMapping,
  esQuery,
} from "../../api/es";
import type { EsCondition, EsHit, EsQueryResult } from "../../api/es";

/** 条件行比后端多一个本地 key，方便增删时不串行。 */
type CondRow = EsCondition & { key: number };

const OPS = [
  { value: "eq", label: "等于" },
  { value: "ne", label: "不等于" },
  { value: "like", label: "包含" },
  { value: "phrase", label: "短语包含" },
  { value: "prefix", label: "前缀是" },
  { value: "wildcard", label: "通配" },
  { value: "gt", label: "大于" },
  { value: "gte", label: "大于等于" },
  { value: "lt", label: "小于" },
  { value: "lte", label: "小于等于" },
  { value: "exists", label: "字段存在" },
];

const PAGE_SIZES = [20, 50, 100];
/** 收起条件时的一行摘要：用符号比「大于等于」省地方 */
const OP_SYMBOL: Record<string, string> = {
  eq: "=",
  ne: "≠",
  like: "~",
  phrase: "≈",
  prefix: "^",
  wildcard: "≈*",
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
  exists: "存在",
};
/** 表格里最多展开多少列，剩下的在文档详情里看 */
const MAX_COLUMNS = 12;

let rowSeq = 1;
const emptyRow = (): CondRow => ({ key: rowSeq++, field: "", op: "eq", value: "" });

function cellText(v: unknown): string {
  if (v === null || v === undefined) return "";
  /** 数组（如 tags）摊成 a, b，比 ["a","b"] 好读 */
  if (Array.isArray(v)) return v.map(cellText).join(", ");
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

/** 与后端 splitValues 同口径：空格/逗号分隔＝多值（任一命中），双引号包住＝单个带空格的值 */
function splitVals(v: string): string[] {
  const s = v.trim();
  if (!s) return [];
  if (s.length >= 2 && s.startsWith('"') && s.endsWith('"')) return [s.slice(1, -1).trim()];
  if (s.length > 200) return [s];
  // 直接粘 SQL IN 片段（'INFO','WARN') 也能拆干净
  const parts = s
    .split(/[\s,，、]+/)
    .map((t) => t.replace(/^['"()[\]]+|['"()[\]]+$/g, ""))
    .filter(Boolean);
  if (parts.length <= 1 || parts.length > 32) return [s];
  return parts;
}

/** 「等于 / 不等于」的值按 SQL IN 的写法做成列表：一个词一枚 chip，空格/逗号/回车确认。 */
function ValueListInput({
  value,
  onChange,
  placeholder,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
}) {
  const [draft, setDraft] = useState("");
  const items = splitVals(value);

  const commit = (raw: string) => {
    const add = splitVals(raw);
    if (!add.length) {
      setDraft("");
      return;
    }
    const next: string[] = [];
    [...items, ...add].forEach((t) => {
      if (!next.includes(t)) next.push(t);
    });
    onChange(next.join(" "));
    setDraft("");
  };

  const drop = (i: number) => onChange(items.filter((_, k) => k !== i).join(" "));

  return (
    <div className="flex min-h-7 flex-1 flex-wrap items-center gap-1 rounded border border-line bg-surface-panel px-1.5 py-0.5">
      {items.map((t, i) => (
        <span
          key={`${t}-${i}`}
          className="inline-flex items-center gap-0.5 rounded bg-surface-raised px-1 py-0.5 text-[11px] text-content"
        >
          {t}
          <button
            type="button"
            onClick={() => drop(i)}
            className="cursor-pointer text-content-faint hover:text-content"
            title="移除"
          >
            <X className="h-3 w-3" />
          </button>
        </span>
      ))}
      <input
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === " " || e.key === "," || e.key === "，" || e.key === "、") {
            e.preventDefault();
            commit(draft);
          } else if (e.key === "Enter") {
            commit(draft);
          } else if (e.key === "Backspace" && !draft && items.length) {
            drop(items.length - 1);
          }
        }}
        onBlur={() => commit(draft)}
        placeholder={items.length ? "" : placeholder}
        className="min-w-[96px] flex-1 bg-transparent px-1 py-0.5 text-xs outline-none placeholder:text-content-faint"
      />
    </div>
  );
}

/** _source 拍平成「a.b」列，嵌套只下探一层，再深就整段 JSON 显示。 */
function flatten(
  src: Record<string, unknown>,
  out: Record<string, string>,
  prefix = "",
  depth = 0
): void {
  Object.keys(src).forEach((k) => {
    const v = src[k];
    const key = prefix ? `${prefix}.${k}` : k;
    if (v && typeof v === "object" && !Array.isArray(v) && depth < 1) {
      flatten(v as Record<string, unknown>, out, key, depth + 1);
    } else {
      out[key] = cellText(v);
    }
  });
}

function totalOf(r: EsQueryResult | null): number {
  const t = r?.hits?.total;
  if (typeof t === "number") return t;
  return t?.value ?? 0;
}

/** 每个「连接 + 索引」记住上次执行的条件：切到别的连接标签再切回来，条件还在 */
type SavedCond = { rows: CondRow[]; logic: "and" | "or"; size: number };

const condKey = (connId: string, index: string) => `omni.es.cond.${connId}.${index}`;

function readCond(connId: string, index: string): SavedCond | null {
  try {
    const raw = sessionStorage.getItem(condKey(connId, index));
    if (!raw) return null;
    const v = JSON.parse(raw) as SavedCond;
    if (!Array.isArray(v?.rows) || v.rows.length === 0) return null;
    return { rows: v.rows, logic: v.logic === "or" ? "or" : "and", size: v.size || 20 };
  } catch {
    return null;
  }
}

/** mapping 里把 properties 摊平成「字段名 → 类型」，字段联想与类型提示都用它。 */
function mappingFields(
  node: unknown,
  prefix = "",
  depth = 0,
  out: Record<string, string> = {}
): Record<string, string> {
  if (!node || typeof node !== "object" || depth > 3) return out;
  const props = (node as { properties?: Record<string, unknown> }).properties;
  if (!props) return out;
  Object.keys(props).forEach((k) => {
    const full = prefix ? `${prefix}.${k}` : k;
    const self = props[k] as { type?: string } | undefined;
    out[full] = self?.type ?? "object";
    mappingFields(props[k], full, depth + 1, out);
  });
  return out;
}

export default function EsDocWorkbench({
  connId,
  index,
  onDocsChanged,
}: {
  connId: string;
  index: string;
  onDocsChanged?: () => void;
}) {  const { message, modal } = App.useApp();
  const editorDark = useThemeStore((s) => s.dark);

  const [rows, setRows] = useState<CondRow[]>([emptyRow()]);
  const [logic, setLogic] = useState<"and" | "or">("and");
  const [size, setSize] = useState(PAGE_SIZES[0]);
  const [page, setPage] = useState(0);
  const [result, setResult] = useState<EsQueryResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [checked, setChecked] = useState<string[]>([]);
  const [fieldTypes, setFieldTypes] = useState<Record<string, string>>({});

  // 文档编辑 / 详情
  const [docModal, setDocModal] = useState<{ mode: "view" | "edit" | "create"; id: string } | null>(
    null
  );
  const [docText, setDocText] = useState("{}");
  const [saving, setSaving] = useState(false);
  const [dslVisible, setDslVisible] = useState(false);
  /** 条件面板做成浮层：常态只占工具行高度，不挤压表格 */
  const [condOpen, setCondOpen] = useState(false);
  /** 浮层宽度按锚点右侧空间算，窄窗口下不溢出 */
  const [condWidth, setCondWidth] = useState(720);
  /** 字段联想下拉：受控，关浮层时一起收，否则会有一层下拉留在表格上 */
  const [fieldDropOpen, setFieldDropOpen] = useState(false);
  const condBtnRef = useRef<HTMLButtonElement | null>(null);
  /** 表格宽过容器时给个可横向滚动的提示，否则滚动条藏在最底部没人发现 */
  const tableWrapRef = useRef<HTMLDivElement | null>(null);
  const [overflowX, setOverflowX] = useState(false);

  const runQuery = useCallback(
    (nextPage: number, nextSize = size) => {
      if (!index) return;
      setLoading(true);
      esQuery(connId, {
        index,
        conditions: rows
          .filter((r) => r.field.trim())
          .map((r) => ({ field: r.field.trim(), op: r.op, value: r.value })),
        logic,
        from: nextPage * nextSize,
        size: nextSize,
      })
        .then((r) => {
          setResult(r);
          setPage(nextPage);
          setChecked([]);
          // 记住这次执行过的条件，切走再切回来能还原
          try {
            sessionStorage.setItem(
              condKey(connId, index),
              JSON.stringify({
                rows: rows.filter((x) => x.field.trim()),
                logic,
                size: nextSize,
              })
            );
          } catch {
            // 存储不可用就只留在内存里
          }
        })
        .catch((e) => toastError("查询失败", e))
        .finally(() => setLoading(false));
    },
    [connId, index, rows, logic, size]
  );

  // 切换索引：还原上次的条件（没有就空条件），直接看第一页数据，不用先点查询
  const firstLoad = useRef("");
  useEffect(() => {
    if (!index || firstLoad.current === index) return;
    firstLoad.current = index;
    const saved = readCond(connId, index);
    const initRows = saved?.rows.length ? saved.rows : [emptyRow()];
    const initLogic = saved?.logic ?? "and";
    const initSize = saved?.size ?? PAGE_SIZES[0];
    setRows(initRows);
    setLogic(initLogic);
    setSize(initSize);
    setResult(null);
    setChecked([]);
    setPage(0);
    setLoading(true);
    esQuery(connId, {
      index,
      conditions: initRows
        .filter((r) => r.field.trim())
        .map((r) => ({ field: r.field.trim(), op: r.op, value: r.value })),
      logic: initLogic,
      from: 0,
      size: initSize,
    })
      .then((r) => setResult(r))
      .catch((e) => toastError("查询失败", e))
      .finally(() => setLoading(false));
    esMapping(connId, index)
      .then((m) => {
        const body = (m as Record<string, any>)[index];
        setFieldTypes(mappingFields(body?.mappings));
      })
      .catch(() => setFieldTypes({}));
  }, [connId, index]);

  const hits: EsHit[] = result?.hits?.hits ?? [];
  const total = totalOf(result);
  const pageCount = Math.max(1, Math.ceil(total / size));

  const columns = useMemo(() => {
    const seen: string[] = [];
    hits.forEach((h) => {
      const flat: Record<string, string> = {};
      flatten(h._source ?? {}, flat);
      Object.keys(flat).forEach((k) => {
        if (!seen.includes(k)) seen.push(k);
      });
    });
    return seen.slice(0, MAX_COLUMNS);
  }, [hits]);

  // 列变多或窗口变窄时判断是否需要横向滚动
  useEffect(() => {
    const el = tableWrapRef.current;
    if (!el) return;
    const check = () => setOverflowX(el.scrollWidth - el.clientWidth > 4);
    check();
    const ro = new ResizeObserver(check);
    ro.observe(el);
    return () => ro.disconnect();
  }, [hits, columns.length]);

  const allChecked = hits.length > 0 && checked.length === hits.length;

  /** 条件区收起状态作为用户偏好存服务端，换设备/回来还是上次的样子 */
  const [condCollapsed, setCondCollapsed] = useState(
    () => prefGet(PREF_KEYS.esCondCollapsed) === "1"
  );
  useEffect(
    () => onPrefChange(PREF_KEYS.esCondCollapsed, (v) => setCondCollapsed(v === "1")),
    []
  );
  const toggleCond = (v: boolean) => {
    setCondCollapsed(v);
    setPref(PREF_KEYS.esCondCollapsed, v ? "1" : "0");
  };

  const condSummary = rows
    .filter((r) => r.field.trim())
    .map((r) => {
      if (r.op === "exists") return `${r.field} 存在`;
      // 多值走 terms，摘要里用集合写法，避免误读成「等于这一整串」
      if (r.op === "eq" || r.op === "ne") {
        const vals = splitVals(r.value);
        if (vals.length > 1) {
          return `${r.field} ${r.op === "eq" ? "∈" : "∉"} {${vals.join(", ")}}`;
        }
      }
      return `${r.field} ${OP_SYMBOL[r.op] ?? r.op} ${r.value}`;
    })
    .join(logic === "and" ? " 且 " : " 或 ");


  const patchRow = (key: number, patch: Partial<CondRow>) =>
    setRows((prev) => prev.map((r) => (r.key === key ? { ...r, ...patch } : r)));

  const removeRow = (key: number) =>
    setRows((prev) => (prev.length === 1 ? [emptyRow()] : prev.filter((r) => r.key !== key)));

  const removeOne = (hit: EsHit) => {
    modal.confirm({
      title: "删除这条文档？",
      content: (
        <div className="text-xs text-content-muted">
          <div>
            索引 <span className="font-mono text-content">{index}</span>
          </div>
          <div>
            _id <span className="font-mono text-content">{hit._id}</span>
          </div>
          <div className="mt-1">删除后不可恢复。</div>
        </div>
      ),
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: () =>
        esDeleteDoc(connId, index, hit._id)
          .then(() => {
            message.success("已删除");
            runQuery(page);
          })
          .catch((e) => {
            toastError("删除失败", e);
            throw e;
          }),
    });
  };

  const removeChecked = () => {
    if (checked.length === 0) return;
    modal.confirm({
      title: `删除选中的 ${checked.length} 条文档？`,
      content: (
        <div className="text-xs text-content-muted">
          索引 <span className="font-mono text-content">{index}</span>
          <div className="mt-1">删除后不可恢复。</div>
        </div>
      ),
      okText: "全部删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: () =>
        esDeleteDocs(connId, index, checked)
          .then((n) => {
            message.success(`已删除 ${n} 条`);
            runQuery(page);
            onDocsChanged?.();
          })
          .catch((e) => {
            toastError("批量删除失败", e);
            throw e;
          }),
    });
  };

  const openCreate = () => {
    setDocText('{\n  \n}');
    setDocModal({ mode: "create", id: "" });
  };

  const openView = (hit: EsHit) => {
    setDocText(JSON.stringify(hit._source ?? {}, null, 2));
    setDocModal({ mode: "view", id: hit._id });
  };

  const openEdit = (hit: EsHit) => {
    setDocText(JSON.stringify(hit._source ?? {}, null, 2));
    setDocModal({ mode: "edit", id: hit._id });
  };

  const saveDoc = () => {
    let parsed: unknown;
    try {
      parsed = JSON.parse(docText || "{}");
    } catch (e) {
      message.error(`JSON 不合法：${(e as Error).message}`);
      return;
    }
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      message.error("文档必须是一个 JSON 对象");
      return;
    }
    setSaving(true);
    esIndexDoc(
      connId,
      index,
      JSON.stringify(parsed),
      docModal?.mode === "edit" ? docModal.id : undefined
    )
      .then(() => {
        message.success(docModal?.mode === "edit" ? "已保存" : "已写入文档");
        setDocModal(null);
        runQuery(page);
        onDocsChanged?.();
      })
      .catch((e) => toastError("写入失败", e))
      .finally(() => setSaving(false));
  };

  return (
    <div className="flex h-full min-h-0 flex-col">
      {/* 条件区：展开时一行一条，收起时压成一行摘要，把高度让给结果表 */}
      {condCollapsed ? (
        <div className="flex shrink-0 items-center gap-2 border-b border-line bg-surface-panel px-3 py-1.5">
          <SlidersHorizontal className="h-3.5 w-3.5 shrink-0 text-content-faint" />
          <span
            className="min-w-0 flex-1 truncate text-[11px] text-content-muted"
            title={condSummary}
          >
            {condSummary || "未设条件，查询全部文档"}
          </span>
          <Button
            size="small"
            type="primary"
            icon={<Search className="h-3.5 w-3.5" />}
            loading={loading}
            onClick={() => runQuery(0)}
          >
            查询
          </Button>
          <Button size="small" type="text" onClick={() => toggleCond(false)}>
            展开条件
          </Button>
        </div>
      ) : (
      <div className="max-h-[45%] shrink-0 overflow-auto border-b border-line bg-surface-panel px-3 py-2">
        <div className="space-y-1.5">
                {rows.map((r, i) => (
                  <div key={r.key} className="flex items-center gap-1.5">
                    {i === 0 ? (
                      <span className="w-9 shrink-0 text-right text-[11px] text-content-faint">条件</span>
                    ) : (
                      <Tooltip title="点击切换条件之间的关系：且 / 或">
                        <button
                          type="button"
                          onClick={() => setLogic(logic === "and" ? "or" : "and")}
                          className="w-9 shrink-0 cursor-pointer rounded text-right text-[11px] text-content-faint hover:text-content"
                        >
                          {logic === "and" ? "且" : "或"}
                        </button>
                      </Tooltip>
                    )}
                    <AutoComplete
                      size="small"
                      className="w-40"
                      open={fieldDropOpen}
                      onDropdownVisibleChange={(o) => setFieldDropOpen(o)}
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
                      onChange={(v) => patchRow(r.key, { op: v })}
                      options={OPS}
                    />
                    {r.op === "eq" || r.op === "ne" ? (
                      <ValueListInput
                        value={r.value}
                        onChange={(v) => patchRow(r.key, { value: v })}
                        placeholder="值，空格分隔多个"
                      />
                    ) : (
                      <Input
                        size="small"
                        className="flex-1"
                        value={r.value}
                        disabled={r.op === "exists"}
                        placeholder={r.op === "exists" ? "该操作无需填值" : "值"}
                        onChange={(e) => patchRow(r.key, { value: e.target.value })}
                        onPressEnter={() => runQuery(0)}
                      />
                    )}
                    {(r.op === "eq" || r.op === "ne") && fieldTypes[r.field.trim()] === "text" && (
                      <Tooltip title="text 字段没法精确等于：改用「短语包含」，或换成 xxx.keyword 这类 keyword 子字段">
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
              <div className="flex items-center gap-2 border-t border-line-subtle pt-2">
                <Button
                  size="small"
                  icon={<Plus className="h-3.5 w-3.5" />}
                  onClick={() => setRows((p) => [...p, emptyRow()])}
                >
                  添加条件
                </Button>
                <span className="text-[11px] text-content-faint">
                  多条件之间按「{logic === "and" ? "且" : "或"}」组合，点行首切换
                </span>
                <Button
                  size="small"
                  onClick={() => {
                    setRows([emptyRow()]);
                    setLogic("and");
                  }}
                >
                  清空条件
                </Button>
                <Button
                  size="small"
                  type="text"
                  onClick={() => toggleCond(true)}
                  title="收起条件，把高度让给结果表"
                >
                  收起条件
                </Button>
                <Button
                  size="small"
                  type="primary"
                  className="ml-auto"
                  icon={<Search className="h-3.5 w-3.5" />}
                  loading={loading}
                  onClick={() => runQuery(0)}
                >
                  查询
                </Button>
              </div>
      </div>
      )}

      {/* 工具行：写操作 + 条件摘要 + 分页，紧贴结果表 */}
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-line bg-surface-panel px-3 py-1.5">
        <Button size="small" icon={<Plus className="h-3.5 w-3.5" />} onClick={openCreate}>
          新增文档
        </Button>
        <Tooltip title="批量删除选中的文档">
          <Button
            size="small"
            danger
            icon={<Trash2 className="h-3.5 w-3.5" />}
            disabled={checked.length === 0}
            onClick={removeChecked}
          >
            删除{checked.length ? `（${checked.length}）` : ""}
          </Button>
        </Tooltip>

        <div className="flex items-center gap-1.5 text-[11px] text-content-muted">
          {overflowX && (
            <Tooltip title="表格较宽，可左右滚动查看更多列；操作列固定在右侧">
              <span className="flex items-center gap-0.5 text-content-faint">
                <MoveHorizontal className="h-3 w-3" />
                可横向滚动
              </span>
            </Tooltip>
          )}
          <span
            title={`本页 ${hits.length} 条${
              typeof result?.took === "number" ? ` · 耗时 ${result.took} ms` : ""
            }${columns.length >= MAX_COLUMNS ? ` · 仅显示前 ${MAX_COLUMNS} 列，点行看完整文档` : ""}`}
          >
            共 {total.toLocaleString()} 条
          </span>
          <span className="text-content-faint">每页</span>
          <Select
            size="small"
            className="w-20"
            value={size}
            onChange={(v) => {
              setSize(v);
              runQuery(0, v);
            }}
            options={PAGE_SIZES.map((n) => ({ value: n, label: `${n} 条` }))}
          />
          <button
            type="button"
            disabled={page <= 0 || loading}
            onClick={() => runQuery(page - 1)}
            className="cursor-pointer rounded p-1 text-content-muted hover:bg-surface-raised hover:text-content disabled:cursor-not-allowed disabled:opacity-40"
            title="上一页"
          >
            <ChevronLeft className="h-3.5 w-3.5" />
          </button>
          <span className="tabular-nums">
            {page + 1} / {pageCount}
          </span>
          <button
            type="button"
            disabled={page + 1 >= pageCount || loading}
            onClick={() => runQuery(page + 1)}
            className="cursor-pointer rounded p-1 text-content-muted hover:bg-surface-raised hover:text-content disabled:cursor-not-allowed disabled:opacity-40"
            title="下一页"
          >
            <ChevronRight className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={() => setDslVisible(true)}
            className="cursor-pointer rounded px-1 py-0.5 text-content-faint hover:bg-surface-raised hover:text-content"
            title="查看引擎本次生成的 DSL"
          >
            DSL
          </button>
        </div>
      </div>

      {/* 结果表 */}
      <div ref={tableWrapRef} className="min-h-0 flex-1 overflow-auto">
        <table className="w-full border-collapse text-xs">
          <thead className="sticky top-0 z-10 bg-surface-panel">
            <tr className="text-content-faint">
              <th className="sticky left-0 z-20 w-8 border-b border-line bg-surface-panel px-2 py-1.5 text-left font-normal">
                <Checkbox
                  checked={allChecked}
                  indeterminate={checked.length > 0 && !allChecked}
                  onChange={(e) => setChecked(e.target.checked ? hits.map((h) => h._id) : [])}
                />
              </th>
              <th className="sticky left-8 z-20 border-b border-r border-line border-r-line-subtle bg-surface-panel px-2 py-1.5 text-left font-normal">
                _id
              </th>
              {columns.map((c) => (
                <th
                  key={c}
                  className="max-w-[240px] truncate border-b border-line px-2 py-1.5 text-left font-normal"
                  title={c}
                >
                  {c}
                </th>
              ))}
              <th className="sticky right-0 w-24 border-b border-l border-line bg-surface-panel px-2 py-1.5 text-right font-normal">
                操作
              </th>
            </tr>
          </thead>
          <tbody>
            {hits.map((h) => {
              const flat: Record<string, string> = {};
              flatten(h._source ?? {}, flat);
              const isChecked = checked.includes(h._id);
              return (
                <tr
                  key={h._id}
                  onClick={() => openView(h)}
                  className={`group cursor-pointer border-b border-line-subtle text-content hover:bg-surface-raised ${
                    isChecked ? "bg-primary/5" : ""
                  }`}
                >
                  <td
                    className="sticky left-0 z-10 bg-surface-panel px-2 py-1 group-hover:bg-surface-raised"
                    onClick={(e) => e.stopPropagation()}
                  >
                    <Checkbox
                      checked={isChecked}
                      onChange={(e) =>
                        setChecked((prev) =>
                          e.target.checked ? [...prev, h._id] : prev.filter((x) => x !== h._id)
                        )
                      }
                    />
                  </td>
                  <td
                    className="sticky left-8 z-10 max-w-[200px] truncate border-r border-line-subtle bg-surface-panel px-2 py-1 font-mono text-content-muted group-hover:bg-surface-raised"
                    title={h._id}
                  >
                    {h._id}
                  </td>
                  {columns.map((c) => (
                    <td
                      key={c}
                      className="max-w-[240px] truncate px-2 py-1 text-content-secondary"
                      title={flat[c] ?? ""}
                    >
                      {flat[c] ?? <span className="text-content-faint">—</span>}
                    </td>
                  ))}
                  <td
                    className="sticky right-0 border-l border-line-subtle bg-surface-panel px-2 py-1 text-right shadow-[-10px_0_10px_-10px_rgba(0,0,0,0.5)] group-hover:bg-surface-raised"
                    onClick={(e) => e.stopPropagation()}
                  >
                    <span className="inline-flex items-center gap-1">
                      <Tooltip title="编辑文档">
                        <button
                          type="button"
                          onClick={() => openEdit(h)}
                          className="cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-primary"
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </button>
                      </Tooltip>
                      <Tooltip title="删除文档">
                        <button
                          type="button"
                          onClick={() => removeOne(h)}
                          className="cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-danger"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </Tooltip>
                    </span>
                  </td>
                </tr>
              );
            })}
            {!loading && hits.length === 0 && (
              <tr>
                <td colSpan={columns.length + 3} className="px-3 py-8 text-center text-content-faint">
                  {total > 0 ? "当前页没有数据" : "没有匹配的文档，换个条件试试"}
                </td>
              </tr>
            )}
            {loading && hits.length === 0 && (
              <tr>
                <td colSpan={columns.length + 3} className="px-3 py-8 text-center text-content-faint">
                  查询中…
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {/* 文档详情 / 编辑 */}
      <Modal
        open={Boolean(docModal)}
        title={
          docModal?.mode === "view"
            ? `文档 ${docModal.id}`
            : docModal?.mode === "edit"
              ? `编辑文档 ${docModal.id}`
              : "新增文档"
        }
        onCancel={() => setDocModal(null)}
        width={760}
        footer={
          docModal?.mode === "view" ? (
            <div className="flex justify-end gap-2">
              <Button
                onClick={() => {
                  navigator.clipboard?.writeText(docText);
                  message.success("已复制");
                }}
                icon={<Copy className="h-3.5 w-3.5" />}
              >
                复制
              </Button>
              <Button type="primary" onClick={() => setDocModal({ mode: "edit", id: docModal.id })}>
                编辑
              </Button>
            </div>
          ) : (
            <div className="flex justify-end gap-2">
              <Button onClick={() => setDocModal(null)}>取消</Button>
              <Button type="primary" loading={saving} onClick={saveDoc}>
                {docModal?.mode === "edit" ? "保存" : "写入"}
              </Button>
            </div>
          )
        }
      >
        <Editor
          height="360px"
          language="json"
          theme={editorDark ? "vs-dark" : "vs"}
          value={docText}
          onChange={(v) => docModal?.mode !== "view" && setDocText(v ?? "")}
          options={{
            minimap: { enabled: false },
            fontSize: 13,
            readOnly: docModal?.mode === "view",
          }}
        />
      </Modal>

      {/* 生成的 DSL */}
      <Modal
        open={dslVisible}
        title="本次查询的 DSL"
        onCancel={() => setDslVisible(false)}
        footer={null}
        width={640}
      >
        <pre className="max-h-[420px] overflow-auto rounded-lg border border-line bg-surface-panel p-3 font-mono text-[11px] text-content-secondary">
          {JSON.stringify(result?._query ?? {}, null, 2)}
        </pre>
      </Modal>
    </div>
  );
}
