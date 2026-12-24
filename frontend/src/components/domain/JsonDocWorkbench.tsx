import { useMemo, useRef, useState, type ReactNode } from "react";
import type { OnMount } from "@monaco-editor/react";
import Editor from "../common/LazyEditor";
import { App, Button, Modal, Segmented, Select, Tooltip } from "antd";
import { ArrowDown, ArrowUp, ArrowUpDown, Copy, Database, LayoutGrid, ListTree, Plus, Search, Trash2 } from "lucide-react";
import { useThemeStore } from "../../stores/themeStore";

type JsonDocWorkbenchProps = {
  /** 顶部显示当前节点：库/集合、索引名；不传就不显示（集合在左侧树里已有选中态） */
  nodeLabel?: string;
  /** 是否选好了集合/索引；没选就不挂编辑器，避免 5×5 空编辑器 */
  ready: boolean;
  notReadyHint: string;
  editorValue: string;
  onEditorChange: (v: string) => void;
  onRun: () => void;
  running: boolean;
  insertLabel: string;
  onInsert: () => void;
  docs: unknown[];
  /** 是否已经执行过查询，用于区分“还没查”和“查了没结果” */
  searched: boolean;
  emptyHint: string;
  /** 传了才出现删除按钮，并带二次确认 */
  onDelete?: (doc: unknown) => Promise<void> | void;
  /** 每次取多少条（有的域由 DSL 自己带 size，就不传） */
  limit?: number;
  onLimitChange?: (n: number) => void;
  limitOptions?: number[];
  /** 编辑器初始高度 */
  editorHeight?: number;
  /** 结果区底部附加内容（分页条等） */
  footer?: ReactNode;
  /** 顶部的额外条件区（Mongo 条件构建器这类），渲染在工具行之上 */
  condBar?: ReactNode;
  /** 收起 JSON 编辑器：条件由 condBar 负责，编辑器会重复 */
  hideEditor?: boolean;
  /** 视图切换与插入按钮交给外部（如条件区那一行）渲染时，整条工具行都不画 */
  hideHeaderBar?: boolean;
  /** 结果视图：表格/JSON；不传则组件内部自己管 */
  view?: "table" | "json";
  onViewChange?: (v: "table" | "json") => void;
  /** 要显示的列；不传就取前 MAX_COLUMNS 列（页面自己管「列」选择器时传进来） */
  columns?: string[];
  /** 是否显示固定的 _id 列，默认显示 */
  showId?: boolean;
  /** 当前服务端排序；传了 onSortChange 才会让表头可点 */
  sort?: { field: string; dir: 1 | -1 } | null;
  onSortChange?: (next: { field: string; dir: 1 | -1 } | null) => void;
};

const MIN_EDITOR_H = 96;
/** 表格最多展示这么多字段列，其余点行看完整文档（和 ES 工作台一致） */
const MAX_COLUMNS = 12;

/** 单元格文本：对象/数组压成一行 JSON，null 显式写出来，避免空白看不出是空值 */
function cellText(v: unknown): string {
  if (v === null) return "null";
  if (v === undefined) return "";
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
}

/** 文档拍平成「a.b」列，嵌套只下探一层，再深就整段 JSON 显示 */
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

/**
 * 文档里出现过的字段（拍平后的列名），给「列」选择器用；_id 有固定第一列，不算在内。
 */
export function docColumns(docs: unknown[], cap = 80): string[] {
  const seen: string[] = [];
  docs.forEach((d) => {
    if (!d || typeof d !== "object") return;
    const flat: Record<string, string> = {};
    flatten(d as Record<string, unknown>, flat);
    Object.keys(flat).forEach((k) => {
      if (k !== "_id" && !seen.includes(k)) seen.push(k);
    });
  });
  return seen.slice(0, cap);
}

/**
 * Mongo / ES 这类「JSON 条件 + 文档结果」工作台的共用实现。
 * 两个页面原来几乎逐行同构（固定 200/220px 编辑器、pre 列表、hover 删除、无确认），
 * 收敛到这里后行为一致：编辑器高度可拖、删除二次确认、结果可复制、条数可选。
 */
export default function JsonDocWorkbench({
  nodeLabel,
  ready,
  notReadyHint,
  editorValue,
  onEditorChange,
  onRun,
  running,
  insertLabel,
  onInsert,
  docs,
  searched,
  emptyHint,
  onDelete,
  limit,
  onLimitChange,
  limitOptions = [20, 50, 100, 200],
  editorHeight = 200,
  footer,
  condBar,
  hideEditor = false,
  hideHeaderBar = false,
  view: viewProp,
  onViewChange,
  columns: columnsProp,
  showId = true,
  sort,
  onSortChange,
}: JsonDocWorkbenchProps) {
  const editorDark = useThemeStore((s) => s.dark);
  const { message, modal } = App.useApp();
  const [height, setHeight] = useState(editorHeight);
  const [dragging, setDragging] = useState(false);
  // 表格更适合扫字段，JSON 更适合看嵌套，两种都留
  const [viewInner, setViewInner] = useState<"table" | "json">("table");
  // 外部要把它挪到条件行里（Mongo）时走受控
  const view = viewProp ?? viewInner;
  const setView = (v: "table" | "json") => {
    if (onViewChange) onViewChange(v);
    else setViewInner(v);
  };
  const [detail, setDetail] = useState<unknown | null>(null);
  const wrapRef = useRef<HTMLDivElement>(null);

  const allColumns = useMemo(() => docColumns(docs), [docs]);
  // 页面自己带「列」选择器时按它的来，否则默认前 MAX_COLUMNS 列
  const columns = columnsProp ?? allColumns.slice(0, MAX_COLUMNS);

  /** 表头点击循环：升序 → 降序 → 不排序 */
  const cycleSort = (field: string) => {
    if (!onSortChange) return;
    if (!sort || sort.field !== field) onSortChange({ field, dir: 1 });
    else if (sort.dir === 1) onSortChange({ field, dir: -1 });
    else onSortChange(null);
  };

  const sortIcon = (field: string) =>
    sort && sort.field === field ? (
      sort.dir === 1 ? (
        <ArrowUp className="h-3 w-3 shrink-0 text-primary" />
      ) : (
        <ArrowDown className="h-3 w-3 shrink-0 text-primary" />
      )
    ) : (
      <ArrowUpDown className="h-3 w-3 shrink-0 opacity-0 group-hover/th:opacity-60" />
    );

  // monaco-vscode-api 的 layout 服务接管后不会跟随容器，首次挂载可能是 5×5
  const handleMount: OnMount = (editor) => {
    const ro = new ResizeObserver(() => editor.layout());
    ro.observe(editor.getContainerDomNode());
    editor.layout();
  };

  const onDragStart = (e: React.PointerEvent<HTMLDivElement>) => {
    e.preventDefault();
    const startY = e.clientY;
    const startH = height;
    const maxH = Math.max(MIN_EDITOR_H, (wrapRef.current?.clientHeight ?? 600) - 160);
    e.currentTarget.setPointerCapture(e.pointerId);
    setDragging(true);

    const move = (ev: PointerEvent) => {
      setHeight(Math.min(Math.max(startH + ev.clientY - startY, MIN_EDITOR_H), maxH));
    };
    const up = () => {
      setDragging(false);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      document.body.style.cursor = "";
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    document.body.style.cursor = "row-resize";
  };

  const confirmDelete = (doc: unknown) => {
    if (!onDelete) return;
    modal.confirm({
      title: "删除这条文档？",
      content: "删除后无法恢复，请确认过滤条件无误。",
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: () => onDelete(doc),
    });
  };

  const copyDoc = (doc: unknown) => {
    const text = JSON.stringify(doc, null, 2);
    navigator.clipboard?.writeText(text).then(
      () => message.success("已复制 JSON"),
      () => message.error("复制失败，请手动选择文本")
    );
  };

  return (
    <div ref={wrapRef} className="flex min-h-0 flex-1 flex-col">
      {condBar}

      {!hideHeaderBar && (
      <div className="flex items-center gap-2 border-b border-line px-4 py-2">
        {nodeLabel && <span className="truncate text-sm text-content-muted">{nodeLabel}</span>}
        <div className="ml-auto flex shrink-0 items-center gap-2">
          <Segmented
            size="small"
            value={view}
            onChange={(v) => setView(v as "table" | "json")}
            options={[
              { value: "table", icon: <LayoutGrid className="h-3.5 w-3.5" />, title: "表格" },
              { value: "json", icon: <ListTree className="h-3.5 w-3.5" />, title: "JSON" },
            ]}
          />
          <Button icon={<Plus className="h-4 w-4" />} onClick={onInsert} disabled={!ready}>
            {insertLabel}
          </Button>
          {/* 条件模式下查询按钮在条件区里，这里再来一个就重复了 */}
          {!hideEditor && (
            <Button
              type="primary"
              icon={<Search className="h-4 w-4" />}
              loading={running}
              disabled={!ready}
              onClick={onRun}
            >
              查询
            </Button>
          )}
        </div>
      </div>
      )}

      {ready ? (
        <>
          {!hideEditor && (
          <div style={{ height }} className="relative shrink-0 overflow-hidden border-b border-line">
            <Editor
              height="100%"
              language="json"
              theme={editorDark ? "vs-dark" : "vs"}
              value={editorValue}
              onChange={(v) => onEditorChange(v ?? "")}
              onMount={handleMount}
              options={{ minimap: { enabled: false }, fontSize: 13, scrollBeyondLastLine: false }}
            />
            <div
              role="separator"
              aria-orientation="horizontal"
              aria-label="调整条件编辑器高度"
              tabIndex={0}
              onPointerDown={onDragStart}
              onDoubleClick={() => setHeight(editorHeight)}
              onKeyDown={(e) => {
                if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
                e.preventDefault();
                setHeight((h) => Math.max(MIN_EDITOR_H, h + (e.key === "ArrowUp" ? -16 : 16)));
              }}
              className={`group absolute inset-x-0 bottom-0 z-10 flex h-[6px] cursor-row-resize items-center justify-center outline-none ${
                dragging ? "bg-primary/40" : "hover:bg-primary/25"
              }`}
            />
          </div>
          )}

          {view === "table" ? (
            <div className="min-h-0 flex-1 overflow-auto">
              <table className="w-full border-collapse text-xs">
                <thead className="sticky top-0 z-10 bg-surface-panel">
                  <tr className="text-content-faint">
                    {showId && (
                      <th
                        onClick={onSortChange ? () => cycleSort("_id") : undefined}
                        title={onSortChange ? "_id：点击排序（升序 → 降序 → 取消）" : undefined}
                        className={`group/th sticky left-0 z-20 w-[180px] border-b border-r border-line bg-surface-panel px-2 py-1.5 text-left font-normal ${
                          onSortChange ? "cursor-pointer select-none hover:text-content" : ""
                        }`}
                      >
                        <span className="inline-flex items-center gap-1">
                          _id
                          {sortIcon("_id")}
                        </span>
                      </th>
                    )}
                    {columns.map((c) => (
                      <th
                        key={c}
                        onClick={onSortChange ? () => cycleSort(c) : undefined}
                        title={
                          onSortChange
                            ? `${c}：点击排序（升序 → 降序 → 取消）`
                            : c
                        }
                        className={`group/th max-w-[240px] truncate border-b border-line px-2 py-1.5 text-left font-normal ${
                          onSortChange ? "cursor-pointer select-none hover:text-content" : ""
                        }`}
                      >
                        <span className="inline-flex items-center gap-1">
                          <span className="truncate">{c}</span>
                          {sortIcon(c)}
                        </span>
                      </th>
                    ))}
                    <th className="sticky right-0 w-16 border-b border-l border-line bg-surface-panel px-2 py-1.5 text-right font-normal">
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {docs.length === 0 && (
                    <tr>
                      <td colSpan={columns.length + 1 + (showId ? 1 : 0)} className="px-3 py-10 text-center text-content-faint">
                        {searched ? "没有匹配的文档" : emptyHint}
                      </td>
                    </tr>
                  )}
                  {docs.map((d, i) => {
                    const obj = (d ?? {}) as Record<string, unknown>;
                    const flat: Record<string, string> = {};
                    flatten(obj, flat);
                    const id = obj._id === undefined ? `#${i + 1}` : cellText(obj._id);
                    return (
                      <tr
                        key={id}
                        onClick={() => setDetail(d)}
                        className="group cursor-pointer border-b border-line-subtle text-content hover:bg-surface-raised"
                      >
                        {showId && (
                          <td
                            className="sticky left-0 z-10 max-w-[180px] truncate border-r border-line-subtle bg-surface-panel px-2 py-1 font-mono text-content-muted group-hover:bg-surface-raised"
                            title={id}
                          >
                            {id}
                          </td>
                        )}
                        {columns.map((c) => (
                          <td
                            key={c}
                            className="max-w-[240px] truncate px-2 py-1 text-content-secondary"
                            title={flat[c] ?? ""}
                          >
                            {flat[c] ? flat[c] : <span className="text-content-faint">—</span>}
                          </td>
                        ))}
                        <td
                          className="sticky right-0 border-l border-line-subtle bg-surface-panel px-2 py-1 text-right group-hover:bg-surface-raised"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <span className="inline-flex items-center gap-1">
                            <Tooltip title="复制 JSON">
                              <button
                                type="button"
                                onClick={() => copyDoc(d)}
                                className="cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-content"
                                aria-label="复制 JSON"
                              >
                                <Copy className="h-3.5 w-3.5" />
                              </button>
                            </Tooltip>
                            {onDelete && (
                              <Tooltip title="删除文档">
                                <button
                                  type="button"
                                  onClick={() => confirmDelete(d)}
                                  className="cursor-pointer rounded p-1 text-content-faint hover:bg-danger/10 hover:text-danger"
                                  aria-label="删除文档"
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </button>
                              </Tooltip>
                            )}
                          </span>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          ) : (
            <div className="min-h-0 flex-1 overflow-auto p-3">
              {docs.length === 0 && (
                <div className="flex h-full items-center justify-center text-sm text-content-faint">
                  {searched ? "没有匹配的文档" : emptyHint}
                </div>
              )}
              {docs.map((d, i) => (
                <div key={i} className="group relative mb-2">
                  <pre className="whitespace-pre-wrap break-all rounded-lg border border-line-subtle bg-surface-panel p-3 pr-16 font-mono text-xs text-content">
                    {JSON.stringify(d, null, 2)}
                  </pre>
                  <div className="absolute right-2 top-2 hidden gap-0.5 group-hover:flex">
                    <button
                      type="button"
                      onClick={() => copyDoc(d)}
                      className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-surface-raised hover:text-content"
                      aria-label="复制 JSON"
                      title="复制 JSON"
                    >
                      <Copy className="h-3.5 w-3.5" />
                    </button>
                    {onDelete && (
                      <button
                        type="button"
                        onClick={() => confirmDelete(d)}
                        className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-danger/10 hover:text-danger"
                        aria-label="删除文档"
                        title="删除文档"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}

          {(footer || (limit !== undefined && onLimitChange)) && (
            <div className="flex shrink-0 flex-wrap items-center gap-2 border-t border-line px-4 py-1.5 text-xs text-content-muted">
              {limit !== undefined && onLimitChange && (
                <Select
                  size="small"
                  value={limit}
                  onChange={onLimitChange}
                  style={{ width: 104 }}
                  aria-label="每次返回条数"
                  options={limitOptions.map((n) => ({ value: n, label: `每次 ${n} 条` }))}
                />
              )}
              {footer}
            </div>
          )}
        </>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 text-sm text-content-faint">
          <Database className="h-6 w-6 text-content-faint/60" />
          {notReadyHint}
        </div>
      )}

      {/* 行详情：表格列宽有限，嵌套字段在这里看完整内容 */}
      <Modal
        open={detail !== null}
        title="文档详情"
        onCancel={() => setDetail(null)}
        width={760}
        footer={
          <div className="flex justify-end gap-2">
            <Button
              icon={<Copy className="h-3.5 w-3.5" />}
              onClick={() => detail !== null && copyDoc(detail)}
            >
              复制
            </Button>
            {onDelete && (
              <Button
                danger
                onClick={() => {
                  const d = detail;
                  setDetail(null);
                  if (d !== null) confirmDelete(d);
                }}
              >
                删除
              </Button>
            )}
            <Button type="primary" onClick={() => setDetail(null)}>
              关闭
            </Button>
          </div>
        }
      >
        <Editor
          height="380px"
          language="json"
          theme={editorDark ? "vs-dark" : "vs"}
          value={JSON.stringify(detail ?? {}, null, 2)}
          options={{ minimap: { enabled: false }, fontSize: 13, readOnly: true }}
        />
      </Modal>
    </div>
  );
}