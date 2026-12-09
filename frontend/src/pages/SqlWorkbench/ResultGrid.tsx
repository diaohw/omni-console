import { useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowUp, ArrowDown, Download } from "lucide-react";
import { App } from "antd";
import type { ResultSet } from "../../api/database";

function formatCell(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

function csvEscape(v: unknown): string {
  const s = formatCell(v);
  if (s.includes(",") || s.includes('"') || s.includes("\n")) {
    return '"' + s.replace(/"/g, '""') + '"';
  }
  return s;
}

function download(filename: string, content: string) {
  const blob = new Blob(["\ufeff" + content], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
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

  const exportCSV = () => {
    const header = result.columns.map((c) => c.name).join(",");
    const rows = sortedRows.map((r) => r.map(csvEscape).join(","));
    download("result.csv", [header, ...rows].join("\n"));
    message.success("已导出 CSV");
  };

  // 行号列宽度：两处必须一致，否则列会错位
  const IDX_CLS = "flex w-14 shrink-0 items-center justify-center border-r border-line";
  const CELL_CLS = "min-w-[140px] flex-1 truncate border-r border-line-subtle px-3 font-mono text-sm";

  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      {/* 工具栏 */}
      <div className="flex items-center gap-2 border-b border-line px-2 py-1">
        <span className="text-xs text-content-muted">
          {result.rowCount} 行
          {result.done === undefined
            ? " · 点击列头排序"
            : result.done
              ? " · 已全部加载"
              : " · 结果集未取完"}
        </span>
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
        <button
          type="button"
          onClick={exportCSV}
          className="ml-auto flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
          title="导出为 CSV"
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
          <div className={`${IDX_CLS} py-2 text-xs text-content-faint`}>#</div>
          {result.columns.map((c, i) => (
            <button
              key={i}
              type="button"
              onClick={() => handleSort(i)}
              className="flex min-w-[140px] flex-1 cursor-pointer items-center truncate border-r border-line px-3 py-2 text-left text-xs font-medium text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
              title={`${c.name} (${c.type})`}
            >
              <span className="truncate">{c.name}</span>
              {sortCol === i &&
                (sortDir === "asc" ? (
                  <ArrowUp className="ml-1 h-3 w-3 shrink-0 text-primary-light" />
                ) : (
                  <ArrowDown className="ml-1 h-3 w-3 shrink-0 text-primary-light" />
                ))}
            </button>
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
                <div className={`${IDX_CLS} text-xs text-content-faint`}>{vi.index + 1}</div>
                {result.columns.map((_, j) => (
                  <div key={j} className={`${CELL_CLS} py-1.5`} title={formatCell(row[j])}>
                    {formatCell(row[j])}
                  </div>
                ))}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
