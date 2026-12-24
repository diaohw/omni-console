import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowUp, ArrowDown, Download, Columns3, Copy } from "lucide-react";
import { App, Button, Checkbox, Dropdown, Input, Modal, Popover } from "antd";
import type { ResultSet } from "../../api/database";
import { formatDisplay, isNumericType, rowsToCopyText, type CopyFormat } from "./exportFormats";

const MIN_COL_W = 120;
const MAX_COL_W = 420;
const IDX_W = 56; // 行号列宽度：两处必须一致，否则列会错位

function formatCell(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

function isNull(v: unknown) {
  return v === null || v === undefined;
}

function csvEscape(v: unknown): string {
  const s = formatCell(v);
  if (s.includes(",") || s.includes('"') || s.includes("\n")) {
    return '"' + s.replace(/"/g, '""') + '"';
  }
  return s;
}

function download(filename: string, content: string) {
  const blob = new Blob(["\ufeff" + content], { type: "text/csv;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

/**
 * 按内容长度估列宽：等宽字体 14px 下单字符约 8.6px，中文按 2 个字符宽算。
 * 系数偏小会让内容被省略号吃掉（比宽一点更难受），所以宁宽勿窄。
 */
async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // 非安全上下文 / 剪贴板权限被拒时退回 execCommand
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try {
      ok = document.execCommand("copy");
    } catch {
      ok = false;
    }
    ta.remove();
    return ok;
  }
}

function estWidth(name: string, sample: string[]): number {
  let max = name.length;
  for (const s of sample) {
    const w = s.replace(/[\u3000-\u9fff\uff00-\uffef]/g, "xx").length;
    if (w > max) max = w;
  }
  return Math.max(MIN_COL_W, Math.min(Math.round(max * 8.6 + 26), MAX_COL_W));
}

export default function ResultGrid({
  result,
  onLoadMore,
  loadingMore = false,
}: {
  result: ResultSet;
  /** 结果集未到末尾时，继续拉取下一块 */
  onLoadMore?: () => void;
  loadingMore?: boolean;
}) {
  const { message } = App.useApp();
  const parentRef = useRef<HTMLDivElement>(null);
  const [sortCol, setSortCol] = useState<number | null>(null);
  const [sortDir, setSortDir] = useState<"asc" | "desc">("asc");
  const [manualW, setManualW] = useState<Record<number, number>>({});
  const [resizing, setResizing] = useState<number | null>(null);
  const [hiddenCols, setHiddenCols] = useState<Set<number>>(new Set());
  const [colQuery, setColQuery] = useState("");
  const [transposed, setTransposed] = useState(false);
  const [hydrated, setHydrated] = useState(false);
  const [selectedRows, setSelectedRows] = useState<Set<number>>(new Set());
  const [activeCell, setActiveCell] = useState<{ row: number; col: number } | null>(null);
  const [detailCell, setDetailCell] = useState<{ row: number; col: number } | null>(null);
  const hasMore = result.done === false && !!result.queryId;

  // 列宽按「列名:类型」签名持久化，切回同一查询结构时沿用用户拖拽结果
  const widthKey = useMemo(
    () =>
      "omni.resultWidths:" +
      result.columns.map((c) => `${c.name}:${c.type}`).join("|").slice(0, 200),
    [result.columns]
  );

  useEffect(() => {
    setHydrated(false);
    setHiddenCols(new Set());
    setColQuery("");
    setTransposed(false);
    setSortCol(null);
    setSelectedRows(new Set());
    setActiveCell(null);
    setDetailCell(null);
    try {
      const raw = localStorage.getItem(widthKey);
      const parsed = raw ? (JSON.parse(raw) as Record<number, number>) : {};
      const next: Record<number, number> = {};
      for (const [k, v] of Object.entries(parsed || {})) {
        const idx = Number(k);
        if (Number.isInteger(idx) && idx >= 0 && idx < result.columns.length && typeof v === "number") {
          next[idx] = Math.min(Math.max(v, MIN_COL_W), 720);
        }
      }
      setManualW(next);
    } catch {
      setManualW({});
    }
    setHydrated(true);
  }, [widthKey, result.columns.length]);

  useEffect(() => {
    if (!hydrated) return;
    try {
      localStorage.setItem(widthKey, JSON.stringify(manualW));
    } catch {
      // 本地存储不可用时忽略，不影响功能
    }
  }, [manualW, widthKey, hydrated]);

  const visibleIdx = useMemo(
    () => result.columns.map((_, i) => i).filter((i) => !hiddenCols.has(i)),
    [result.columns, hiddenCols]
  );

  const sortedRows = useMemo(() => {
    if (sortCol === null) return result.rows;
    const sorted = [...result.rows].sort((a, b) => {
      const av = a[sortCol];
      const bv = b[sortCol];
      if (av === bv) return 0;
      if (av === null || av === undefined) return 1;
      if (bv === null || bv === undefined) return -1;
      const cmp = String(av).localeCompare(String(bv), undefined, { numeric: true });
      return sortDir === "asc" ? cmp : -cmp;
    });
    return sorted;
  }, [result, sortCol, sortDir]);

  // 自适应列宽：取表头和前 200 行的内容长度，用户拖过的列以用户为准
  const autoWidths = useMemo(
    () =>
      result.columns.map((c, j) =>
        estWidth(
          c.name,
          sortedRows.slice(0, 200).map((r) => formatCell(r[j]))
        )
      ),
    [result.columns, sortedRows]
  );

  const widthOf = useCallback(
    (j: number) => manualW[j] ?? autoWidths[j] ?? MIN_COL_W,
    [manualW, autoWidths]
  );

  const rowVirtualizer = useVirtualizer({
    count: sortedRows.length,
    getScrollElement: () => parentRef.current,
    estimateSize: () => 32,
    overscan: 10,
  });

  const handleSort = (i: number) => {
    setSelectedRows(new Set());
    setActiveCell(null);
    if (sortCol === i) {
      setSortDir((d) => (d === "asc" ? "desc" : "asc"));
    } else {
      setSortCol(i);
      setSortDir("asc");
    }
  };

  const startResize = (e: React.PointerEvent<HTMLDivElement>, j: number) => {
    e.preventDefault();
    e.stopPropagation();
    const startX = e.clientX;
    const startW = widthOf(j);
    e.currentTarget.setPointerCapture(e.pointerId);
    setResizing(j);
    const move = (ev: PointerEvent) => {
      const next = Math.min(Math.max(startW + ev.clientX - startX, MIN_COL_W), 720);
      setManualW((m) => ({ ...m, [j]: next }));
    };
    const up = () => {
      setResizing(null);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      document.body.style.cursor = "";
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    document.body.style.cursor = "col-resize";
  };

  const copyCell = async (v: unknown) => {
    const text = formatCell(v);
    const ok = await copyText(text);
    if (!ok) {
      message.error("复制失败，请手动选中复制");
      return;
    }
    message.success(`已复制：${text.length > 40 ? text.slice(0, 40) + "…" : text}`);
  };

  const copyAll = async (format: CopyFormat) => {
    const text = rowsToCopyText(
      result.columns.map((c) => ({ name: c.name, dataType: c.type })),
      sortedRows,
      format
    );
    const ok = await copyText(text);
    if (ok) message.success(`已复制 ${sortedRows.length} 行（${format}）`);
    else message.error("复制失败");
  };

  const copySelected = async (format: CopyFormat) => {
    const rows = sortedRows.filter((_, i) => selectedRows.has(i));
    if (rows.length === 0) {
      message.warning("请先勾选行");
      return;
    }
    const cols = visibleIdx.map((i) => result.columns[i]);
    const projected = rows.map((r) => visibleIdx.map((i) => r[i]));
    const text = rowsToCopyText(
      cols.map((c) => ({ name: c.name, dataType: c.type })),
      projected,
      format
    );
    const ok = await copyText(text);
    if (ok) message.success(`已复制选中 ${rows.length} 行（${format}）`);
    else message.error("复制失败");
  };

  const detailValue = useMemo(() => {
    if (!detailCell) return { raw: "", pretty: "", type: "", name: "" };
    const col = result.columns[detailCell.col];
    const v = sortedRows[detailCell.row]?.[detailCell.col];
    const raw = v === null || v === undefined ? "NULL" : formatDisplay(v);
    let pretty = raw;
    if (typeof v === "object" && v !== null) {
      try {
        pretty = JSON.stringify(v, null, 2);
      } catch {
        pretty = raw;
      }
    } else if (typeof v === "string") {
      const trimmed = v.trim();
      if (
        (trimmed.startsWith("{") && trimmed.endsWith("}")) ||
        (trimmed.startsWith("[") && trimmed.endsWith("]"))
      ) {
        try {
          pretty = JSON.stringify(JSON.parse(trimmed), null, 2);
        } catch {
          pretty = raw;
        }
      }
    }
    return { raw, pretty, type: col?.type ?? "", name: col?.name ?? "" };
  }, [detailCell, result.columns, sortedRows]);

  const selectionSummary = useMemo(() => {
    if (selectedRows.size === 0) return null;
    const rows = sortedRows.filter((_, i) => selectedRows.has(i));
    const parts: string[] = [];
    for (const ci of visibleIdx) {
      const c = result.columns[ci];
      if (!isNumericType(c.type)) continue;
      const nums = rows
        .map((r) => r[ci])
        .filter((v) => v !== null && v !== undefined && v !== "" && Number.isFinite(Number(v)))
        .map(Number);
      if (nums.length === 0) continue;
      const sum = nums.reduce((a, b) => a + b, 0);
      const min = Math.min(...nums);
      const max = Math.max(...nums);
      const fmt = (n: number) =>
        Number.isInteger(n) ? String(n) : n.toFixed(4).replace(/\.?0+$/, "");
      parts.push(`${c.name}: 合计 ${fmt(sum)} / 最小 ${fmt(min)} / 最大 ${fmt(max)}`);
    }
    return { count: rows.length, text: parts.join(" · ") };
  }, [selectedRows, sortedRows, visibleIdx, result.columns]);

  const exportCSV = () => {
    const header = result.columns.map((c) => c.name).join(",");
    const rows = sortedRows.map((r) => r.map(csvEscape).join(","));
    download("result.csv", [header, ...rows].join("\n"));
    if (hasMore) {
      message.warning(`已导出当前已加载的 ${sortedRows.length} 行（结果集未取完）`);
    } else {
      message.success(`已导出 ${sortedRows.length} 行`);
    }
  };

  // 排序只作用于已加载的行：结果没取完时必须说清楚，否则排序结果是假象
  const sortScopeHint =
    sortCol !== null && hasMore ? `仅对已加载的 ${sortedRows.length} 行排序` : null;

  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      {/* 工具栏 */}
      <div className="flex items-center gap-2 border-b border-line px-2 py-1">
        <span className="text-xs text-content-muted">
          {result.rowCount} 行
          {result.done === true
            ? " · 已全部加载"
            : result.done === false
              ? " · 结果集未取完"
              : " · 点击列头排序"}
        </span>
        {sortScopeHint && (
          <span
            className="shrink-0 rounded bg-warning/10 px-1.5 py-0.5 text-[11px] text-warning"
            title="结果集还没取完，排序只覆盖已加载的部分"
          >
            {sortScopeHint}
          </span>
        )}
        {hasMore && onLoadMore && (
          <button
            type="button"
            onClick={onLoadMore}
            disabled={loadingMore}
            className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-primary transition-colors hover:bg-surface-raised disabled:cursor-default disabled:opacity-60"
            title="继续从引擎拉取下一块数据"
          >
            {loadingMore ? "加载中…" : "加载更多"}
          </button>
        )}
        {sortCol !== null && (
          <button
            type="button"
            onClick={() => setSortCol(null)}
            className="shrink-0 cursor-pointer rounded px-2 py-1 text-[11px] text-content-faint transition-colors hover:bg-surface-raised hover:text-content"
            title="恢复查询返回的原始顺序"
          >
            清除排序
          </button>
        )}
        <button
          type="button"
          onClick={() => setTransposed((v) => !v)}
          className={`ml-auto shrink-0 cursor-pointer rounded px-2 py-1 text-[11px] transition-colors hover:bg-surface-raised ${
            transposed ? "bg-primary-subtle text-primary-light" : "text-content-secondary hover:text-content"
          }`}
          title="切换行/列转置视图"
        >
          转置
        </button>
        <Popover
          trigger="click"
          placement="bottomRight"
          content={
            <div className="w-56">
              <div className="mb-2 flex items-center justify-between">
                <span className="text-xs text-content-muted">显示列</span>
                <button
                  type="button"
                  onClick={() => {
                    setHiddenCols(new Set());
                    setColQuery("");
                  }}
                  className="cursor-pointer text-xs text-primary-light hover:text-primary"
                >
                  全部显示
                </button>
              </div>
              <Input
                size="small"
                allowClear
                value={colQuery}
                onChange={(e) => setColQuery(e.target.value)}
                placeholder="搜索列名"
                className="mb-2"
              />
              <div className="max-h-64 overflow-auto pr-1">
                {result.columns.map((c, i) => {
                  if (colQuery && !c.name.toLowerCase().includes(colQuery.toLowerCase())) return null;
                  return (
                    <label key={i} className="flex cursor-pointer items-center gap-1.5 py-0.5">
                      <Checkbox
                        checked={!hiddenCols.has(i)}
                        onChange={(e) =>
                          setHiddenCols((prev) => {
                            const next = new Set(prev);
                            if (e.target.checked) next.delete(i);
                            else next.add(i);
                            return next;
                          })
                        }
                      />
                      <span className="truncate font-mono text-xs" title={`${c.name} (${c.type})`}>
                        {c.name}
                      </span>
                    </label>
                  );
                })}
              </div>
            </div>
          }
        >
          <button
            type="button"
            className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
            title="显示/隐藏列"
          >
            <Columns3 className="h-3.5 w-3.5" />
            {hiddenCols.size > 0 && (
              <span className="font-mono text-[10px]">
                {visibleIdx.length}/{result.columns.length}
              </span>
            )}
          </button>
        </Popover>
        <Dropdown
          trigger={["click"]}
          placement="bottomRight"
          menu={{
            items: [
              { key: "tsv", label: "复制为 TSV" },
              { key: "csv", label: "复制为 CSV" },
              { key: "json", label: "复制为 JSON" },
              { key: "markdown", label: "复制为 Markdown" },
            ],
            onClick: ({ key }) => copyAll(key as CopyFormat),
          }}
        >
          <button
            type="button"
            className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
            title="复制已加载结果"
          >
            <Copy className="h-3.5 w-3.5" />
            复制
          </button>
        </Dropdown>
        <Dropdown
          trigger={["click"]}
          placement="bottomRight"
          menu={{
            items: [
              { key: "tsv", label: "复制选中为 TSV" },
              { key: "csv", label: "复制选中为 CSV" },
              { key: "json", label: "复制选中为 JSON" },
              { key: "markdown", label: "复制选中为 Markdown" },
            ],
            onClick: ({ key }) => copySelected(key as CopyFormat),
          }}
        >
          <button
            type="button"
            disabled={selectedRows.size === 0}
            className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
            title="复制选中行（按当前可见列）"
          >
            <Copy className="h-3.5 w-3.5" />
            复制选中
            {selectedRows.size > 0 && (
              <span className="font-mono text-[10px]">{selectedRows.size}</span>
            )}
          </button>
        </Dropdown>
        <button
          type="button"
          onClick={exportCSV}
          className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
          title={hasMore ? `导出已加载的 ${sortedRows.length} 行` : "导出为 CSV"}
        >
          <Download className="h-3.5 w-3.5" />
          导出 CSV
        </button>
      </div>

      {/*
        表头与数据行放在同一个滚动容器内：
        - 横向滚动时表头跟着动（不会错位）
        - 纵向滚动时表头随内容一起滚走（不做吸顶，避免遮住前几行）
        - 两者共用容器宽度，列宽严格一致
      */}
      <div ref={parentRef} className="min-h-0 flex-1 overflow-auto">
        {/* 表头（不吸顶，跟随滚动） */}
        <div className="flex border-b border-line bg-surface-panel">
          <div
            style={{ width: 34 }}
            className="flex shrink-0 items-center justify-center border-r border-line py-2"
          >
            <Checkbox
              checked={sortedRows.length > 0 && selectedRows.size === sortedRows.length}
              indeterminate={selectedRows.size > 0 && selectedRows.size < sortedRows.length}
              disabled={sortedRows.length === 0}
              onChange={(e) => {
                if (e.target.checked) {
                  setSelectedRows(new Set(sortedRows.map((_, i) => i)));
                } else {
                  setSelectedRows(new Set());
                }
              }}
              title="全选 / 取消全选已加载行"
            />
          </div>
          <div
            style={{ width: IDX_W }}
            className="flex shrink-0 items-center justify-center border-r border-line py-2 text-xs text-content-faint"
          >
            #
          </div>
          {visibleIdx.map((i) => {
            const c = result.columns[i];
            return (
            <div
              key={i}
              style={{ width: widthOf(i) }}
              className="relative flex shrink-0 items-center border-r border-line"
            >
              <button
                type="button"
                onClick={() => handleSort(i)}
                className="flex min-w-0 flex-1 cursor-pointer items-center truncate px-3 py-2 text-left text-xs font-medium text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
                title={`${c.name} (${c.type})${hasMore ? " · 结果未取完，排序仅覆盖已加载行" : ""}`}
              >
                <span className="truncate">{c.name}</span>
                {sortCol === i &&
                  (sortDir === "asc" ? (
                    <ArrowUp className="ml-1 h-3 w-3 shrink-0 text-primary-light" />
                  ) : (
                    <ArrowDown className="ml-1 h-3 w-3 shrink-0 text-primary-light" />
                  ))}
              </button>
              {/* 拖拽调列宽，双击回到按内容自适应 */}
              <div
                role="separator"
                aria-orientation="vertical"
                aria-label={`调整 ${c.name} 列宽`}
                onPointerDown={(e) => startResize(e, i)}
                onDoubleClick={() => setManualW((m) => {
                  const next = { ...m };
                  delete next[i];
                  return next;
                })}
                className={`absolute inset-y-0 right-0 z-10 w-[5px] cursor-col-resize ${
                  resizing === i ? "bg-primary/60" : "hover:bg-primary/40"
                }`}
              />
            </div>
          );
          })}
        </div>

        {/* 数据区（虚拟滚动 / 转置视图） */}
        {transposed ? (
          <div className="min-w-max">
            {visibleIdx.length === 0 ? (
              <div className="p-4 text-xs text-content-faint">没有可显示的列</div>
            ) : (
              <>
                <div className="flex border-b border-line bg-surface-panel">
                  <div
                    style={{ width: 180 }}
                    className="sticky left-0 z-10 shrink-0 border-r border-line bg-surface-panel px-3 py-2 text-xs font-medium text-content-secondary"
                  >
                    列 / 行
                  </div>
                  {sortedRows.map((_, ri) => (
                    <div
                      key={ri}
                      style={{ width: 140 }}
                      className="shrink-0 border-r border-line px-3 py-2 text-xs text-content-faint"
                    >
                      {ri + 1}
                    </div>
                  ))}
                </div>
                {visibleIdx.map((ci) => {
                  const c = result.columns[ci];
                  return (
                    <div key={ci} className="flex border-b border-line-subtle hover:bg-surface-raised">
                      <div
                        style={{ width: 180 }}
                        className="sticky left-0 z-10 shrink-0 truncate border-r border-line bg-surface px-3 py-1.5 font-mono text-xs font-medium text-content-secondary"
                        title={`${c.name} (${c.type})`}
                      >
                        {c.name}
                      </div>
                      {sortedRows.map((row, ri) => {
                        const v = row[ci];
                        const active = activeCell?.row === ri && activeCell?.col === ci;
                        return (
                          <div
                            key={ri}
                            style={{ width: 140 }}
                            onClick={() => setActiveCell({ row: ri, col: ci })}
                            onContextMenu={(e) => {
                              e.preventDefault();
                              setActiveCell({ row: ri, col: ci });
                              setDetailCell({ row: ri, col: ci });
                            }}
                            onDoubleClick={() => copyCell(v)}
                            className={`shrink-0 cursor-default truncate border-r border-line-subtle px-3 py-1.5 font-mono text-sm ${
                              isNull(v) ? "italic text-content-faint" : ""
                            } ${active ? "bg-primary-subtle outline outline-1 outline-primary/30" : ""}`}
                            title={`${formatCell(v)}（双击复制，右键查看详情）`}
                          >
                            {formatCell(v)}
                          </div>
                        );
                      })}
                    </div>
                  );
                })}
              </>
            )}
          </div>
        ) : (
        <div style={{ height: rowVirtualizer.getTotalSize(), position: "relative" }}>
          {rowVirtualizer.getVirtualItems().map((vi) => {
            const row = sortedRows[vi.index];
            return (
              <div
                key={vi.key}
                className={`absolute inset-x-0 flex border-b border-line-subtle hover:bg-surface-raised ${
                  selectedRows.has(vi.index) ? "bg-primary-subtle/40" : ""
                }`}
                style={{ height: vi.size, transform: `translateY(${vi.start}px)` }}
              >
                <div
                  style={{ width: 34 }}
                  className="flex shrink-0 items-center justify-center border-r border-line-subtle"
                >
                  <Checkbox
                    checked={selectedRows.has(vi.index)}
                    onChange={(e) =>
                      setSelectedRows((prev) => {
                        const next = new Set(prev);
                        if (e.target.checked) next.add(vi.index);
                        else next.delete(vi.index);
                        return next;
                      })
                    }
                  />
                </div>
                <div
                  style={{ width: IDX_W }}
                  className="flex shrink-0 items-center justify-center border-r border-line text-xs text-content-faint"
                >
                  {vi.index + 1}
                </div>
                {visibleIdx.map((j) => {
                  const nullish = isNull(row[j]);
                  const active = activeCell?.row === vi.index && activeCell?.col === j;
                  return (
                    <div
                      key={j}
                      style={{ width: widthOf(j) }}
                      onClick={() => setActiveCell({ row: vi.index, col: j })}
                      onContextMenu={(e) => {
                        e.preventDefault();
                        setActiveCell({ row: vi.index, col: j });
                        setDetailCell({ row: vi.index, col: j });
                      }}
                      onDoubleClick={() => copyCell(row[j])}
                      className={`shrink-0 cursor-default truncate border-r border-line-subtle px-3 py-1.5 font-mono text-sm ${
                        nullish ? "italic text-content-faint" : ""
                      } ${active ? "bg-primary-subtle outline outline-1 outline-primary/30" : ""}`}
                      title={`${formatCell(row[j])}（双击复制，右键查看详情）`}
                    >
                      {formatCell(row[j])}
                    </div>
                  );
                })}
              </div>
            );
          })}
        </div>
        )}
      </div>

      {/* 行选择汇总与详情入口 */}
      <div className="flex min-h-[28px] items-center gap-2 border-t border-line px-3 py-1 text-[11px] text-content-muted">
        <span className="shrink-0">
          已选 <span className="font-mono text-content">{selectedRows.size}</span> / {sortedRows.length} 行
        </span>
        {selectionSummary?.text && (
          <span className="min-w-0 truncate text-primary-light" title={selectionSummary.text}>
            · {selectionSummary.text}
          </span>
        )}
        <span className="ml-auto shrink-0 text-content-faint">
          {activeCell ? "右键单元格查看详情 · 双击复制" : "勾选行首复选框可批量复制 / 汇总"}
        </span>
      </div>

      {/* 单元格详情 */}
      <Modal
        open={!!detailCell}
        title={`单元格详情${detailValue.name ? ` - ${detailValue.name}` : ""}`}
        onCancel={() => setDetailCell(null)}
        width={720}
        footer={
          <div className="flex justify-end gap-2">
            <Button
              onClick={() => {
                copyText(detailValue.raw).then((ok) =>
                  ok ? message.success("已复制原始值") : message.error("复制失败")
                );
              }}
            >
              复制原始值
            </Button>
            <Button
              onClick={() => {
                copyText(detailValue.pretty).then((ok) =>
                  ok ? message.success("已复制格式化值") : message.error("复制失败")
                );
              }}
            >
              复制格式化值
            </Button>
            <Button type="primary" onClick={() => setDetailCell(null)}>
              关闭
            </Button>
          </div>
        }
      >
        {detailCell && (
          <div className="space-y-2">
            <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-content-muted">
              <span>
                列：<span className="font-mono text-content">{detailValue.name}</span>
              </span>
              <span>
                类型：<span className="font-mono text-content">{detailValue.type}</span>
              </span>
              <span>行：#{detailCell.row + 1}</span>
            </div>
            <pre className="max-h-[420px] overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-3 font-mono text-xs text-content">
              {detailValue.pretty}
            </pre>
          </div>
        )}
      </Modal>
    </div>
  );
}