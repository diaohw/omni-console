import { useEffect, useMemo, useState } from "react";
import { Button, Checkbox, Input, Popover, Tooltip } from "antd";
import { Columns3, Search } from "lucide-react";

/** 默认展示前 12 列，其余的字段在文档详情里看，或者点「列」自己勾 */
export const DEFAULT_COLUMN_COUNT = 12;
/** 字段特别多的索引也不会把下拉撑爆 */
const MAX_PICKABLE = 80;

// v2：这一版把 _id 也存进列表里，旧格式（没有 _id 标记）读不出「是否显示 id」，直接换 key 重来
const storageKey = (prefKey: string) => `omni.cols2.${prefKey}`;

function readCols(prefKey: string): string[] | null {
  if (!prefKey) return null;
  try {
    const raw = localStorage.getItem(storageKey(prefKey));
    if (!raw) return null;
    const v = JSON.parse(raw) as unknown;
    if (!Array.isArray(v)) return null;
    return v.filter((x): x is string => typeof x === "string");
  } catch {
    return null;
  }
}

/**
 * 列显示选择：每个「连接 + 索引/集合」各记一份，存 localStorage。
 * 没存过就是默认前 N 列；存过就严格按存的来，新出现的字段不会自己冒出来。
 */
export function useColumnChoice(
  prefKey: string,
  allColumns: string[],
  defaultCount = DEFAULT_COLUMN_COUNT
) {
  const [savedState, setSavedState] = useState<{ key: string; cols: string[] | null }>(() => ({
    key: prefKey,
    cols: readCols(prefKey),
  }));
  // 换索引/集合（或结果列集）时立即按新 key 读取，不等 effect：
  // 否则当次渲染会拿旧 key 的列选择去过滤新列，可能整表为空。
  const saved = savedState.key === prefKey ? savedState.cols : readCols(prefKey);

  useEffect(() => {
    setSavedState((prev) =>
      prev.key === prefKey ? prev : { key: prefKey, cols: readCols(prefKey) }
    );
  }, [prefKey]);

  const chosen = saved ?? allColumns.slice(0, defaultCount);
  // 字段可能因为换了数据不见了，滤掉
  const selected = useMemo(() => chosen.filter((c) => allColumns.includes(c)), [chosen, allColumns]);
  // _id 是固定的第一列，混在 chosen 里当开关存，默认显示
  const showId = saved ? chosen.includes("_id") : true;

  const set = (next: string[]) => {
    setSavedState({ key: prefKey, cols: next });
    if (!prefKey) return;
    try {
      localStorage.setItem(storageKey(prefKey), JSON.stringify(next));
    } catch {
      // 存储不可用就只留在内存里
    }
  };

  const reset = () => {
    setSavedState({ key: prefKey, cols: null });
    if (!prefKey) return;
    try {
      localStorage.removeItem(storageKey(prefKey));
    } catch {
      // 同上
    }
  };

  /** _id 也允许隐藏：整行都没有 id 时表格更好扫，需要时再调出来 */
  const setShowId = (v: boolean) => {
    const rest = chosen.filter((c) => c !== "_id");
    set(v ? [...rest, "_id"] : rest);
  };

  return { selected, set, reset, showId, setShowId };
}

/** 「列」按钮：勾选要显示的字段，带搜索与全选/默认 */
export default function ColumnPicker({
  allColumns,
  selected,
  onChange,
  onReset,
  showId,
  onShowIdChange,
}: {
  allColumns: string[];
  selected: string[];
  onChange: (next: string[]) => void;
  onReset: () => void;
  /** 传了才显示 _id 开关 */
  showId?: boolean;
  onShowIdChange?: (v: boolean) => void;
}) {
  const [q, setQ] = useState("");
  const [open, setOpen] = useState(false);
  const cols = allColumns.slice(0, MAX_PICKABLE);
  const filtered = q.trim()
    ? cols.filter((c) => c.toLowerCase().includes(q.trim().toLowerCase()))
    : cols;

  // _id 只是个开关标记，不放在字段列表里，但每次写回都要带上，否则会被当成关掉
  const withId = (list: string[]) => (showId !== false ? [...list, "_id"] : list);
  const toggle = (c: string, on: boolean) =>
    onChange(withId(on ? [...selected, c] : selected.filter((x) => x !== c)));

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      trigger="click"
      placement="bottomRight"
      content={
        <div className="w-64">
          <div className="mb-1.5 flex items-center justify-between text-[11px] text-content-muted">
            <span className="tabular-nums">
              显示 {selected.length} / {cols.length} 列
            </span>
            <span className="flex items-center gap-0.5">
              <Button size="small" type="link" className="px-1" onClick={() => onChange(withId(cols))}>
                全选
              </Button>
              <Button size="small" type="link" className="px-1" onClick={onReset}>
                默认
              </Button>
            </span>
          </div>
          <Input
            size="small"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="搜索字段"
            prefix={<Search className="h-3 w-3 text-content-faint" />}
            allowClear
          />
          <div className="mt-1.5 max-h-64 space-y-0.5 overflow-auto pr-1">
            {onShowIdChange && (
              <label className="flex cursor-pointer items-center gap-2 rounded px-1 py-0.5 hover:bg-surface-raised">
                <Checkbox
                  checked={showId !== false}
                  onChange={(e) => onShowIdChange(e.target.checked)}
                />
                <span className="truncate font-mono text-xs text-content">_id</span>
                <span className="ml-auto shrink-0 text-[10px] text-content-faint">固定列</span>
              </label>
            )}
            {filtered.length === 0 && (
              <div className="px-1 py-3 text-center text-[11px] text-content-faint">
                {cols.length ? "没有匹配的字段" : "先查询出数据再看列"}
              </div>
            )}
            {filtered.map((c) => (
              <label
                key={c}
                className="flex cursor-pointer items-center gap-2 rounded px-1 py-0.5 hover:bg-surface-raised"
              >
                <Checkbox
                  checked={selected.includes(c)}
                  onChange={(e) => toggle(c, e.target.checked)}
                />
                <span className="truncate text-xs text-content" title={c}>
                  {c}
                </span>
              </label>
            ))}
          </div>
          {allColumns.length > MAX_PICKABLE && (
            <div className="mt-1 text-[10px] text-content-faint">
              字段过多，只列出前 {MAX_PICKABLE} 个
            </div>
          )}
        </div>
      }
    >
      <Tooltip title="选择要显示的列">
        <Button size="small" icon={<Columns3 className="h-3.5 w-3.5" />} disabled={!allColumns.length}>
          列
        </Button>
      </Tooltip>
    </Popover>
  );
}
