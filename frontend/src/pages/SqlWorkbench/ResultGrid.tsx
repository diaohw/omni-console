import { useCallback, useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowUp, ArrowDown, Download } from "lucide-react";
import { App } from "antd";
import type { ResultSet } from "../../api/database";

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
  const hasMore = result.done === false && !!result.queryId;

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
    let ok = false;
    try {
      await navigator.clipboard.writeText(text);
      ok = true;
    } catch {
      // 非安全上下文 / 剪贴板权限被拒时退回 execCommand
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      try {
        ok = document.execCommand("copy");
      } catch {
        ok = false;
      }
      ta.remove();
    }
    if (!ok) {
      message.error("复制失败，请手动选中复制");
      return;
    }
    message.success(`已复制：${text.length > 40 ? text.slice(0, 40) + "…" : text}`);
  };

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
          onClick={exportCSV}
          className="ml-auto flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
          title={hasMore ? `导出已加载的 ${sortedRows.length} 行` : "导出为 CSV"}
        >
          <Download className="h-3.5 w-3.5" />
          导出 CSV
        </button>
      </div>

      {/*
        表头与数据行放在同一个滚动容器内：
        - 横向滚动时表头跟着动（不会错位）
        - 纵向滚动时表头 sticky 吸顶
        - 两者共用容器宽度，列宽严格一致
      */}
      <div ref={parentRef} className="min-h-0 flex-1 overflow-auto">
        {/* 表头（吸顶） */}
        <div className="sticky top-0 z-10 flex border-b border-line bg-surface-panel">
          <div
            style={{ width: IDX_W }}
            className="flex shrink-0 items-center justify-center border-r border-line py-2 text-xs text-content-faint"
          >
            #
          </div>
          {result.columns.map((c, i) => (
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
          ))}
        </div>

        {/* 数据区（虚拟滚动） */}
        <div style={{ height: rowVirtualizer.getTotalSize(), position: "relative" }}>
          {rowVirtualizer.getVirtualItems().map((vi) => {
            const row = sortedRows[vi.index];
            return (
              <div
                key={vi.key}
                className="absolute inset-x-0 flex border-b border-line-subtle hover:bg-surface-raised"
                style={{ height: vi.size, transform: `translateY(${vi.start}px)` }}
              >
                <div
                  style={{ width: IDX_W }}
                  className="flex shrink-0 items-center justify-center border-r border-line text-xs text-content-faint"
                >
                  {vi.index + 1}
                </div>
                {result.columns.map((_, j) => {
                  const nullish = isNull(row[j]);
                  return (
                    <div
                      key={j}
                      style={{ width: widthOf(j) }}
                      onDoubleClick={() => copyCell(row[j])}
                      className={`shrink-0 cursor-default truncate border-r border-line-subtle px-3 py-1.5 font-mono text-sm ${
                        nullish ? "italic text-content-faint" : ""
                      }`}
                      title={`${formatCell(row[j])}（双击复制）`}
                    >
                      {formatCell(row[j])}
                    </div>
                  );
                })}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}