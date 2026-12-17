import { Button } from "antd";

/** 页码条：页数多时折成 1 … 4 5 6 … 2000，首末页永远在 */
export function pageTokens(cur: number, pages: number): (number | "…")[] {
  if (pages <= 7) return Array.from({ length: pages }, (_, i) => i + 1);
  const set = new Set<number>([1, pages, cur, cur - 1, cur + 1]);
  if (cur <= 4) [2, 3, 4, 5].forEach((n) => set.add(n));
  if (cur >= pages - 3) [pages - 4, pages - 3, pages - 2, pages - 1].forEach((n) => set.add(n));
  const nums = [...set].filter((n) => n >= 1 && n <= pages).sort((a, b) => a - b);
  const out: (number | "…")[] = [];
  nums.forEach((n, i) => {
    if (i > 0 && n - nums[i - 1] > 1) out.push("…");
    out.push(n);
  });
  return out;
}

/**
 * ES / Mongo 结果表共用的翻页条：首页、末页、窗口化页码、跳页输入。
 * page 从 1 开始，页数多的域名（ES 的 from/size、Mongo 的 skip/limit）在回调里自己换算。
 */
export default function Pager({
  page,
  pages,
  disabled = false,
  onChange,
  className = "",
}: {
  page: number;
  pages: number;
  disabled?: boolean;
  onChange: (p: number) => void;
  className?: string;
}) {
  const tokens = pageTokens(page, pages);
  return (
    <div className={`flex flex-wrap items-center justify-end gap-0.5 ${className}`}>
      <Button size="small" type="text" disabled={disabled || page <= 1} onClick={() => onChange(1)}>
        首页
      </Button>
      <Button
        size="small"
        type="text"
        disabled={disabled || page <= 1}
        onClick={() => onChange(page - 1)}
      >
        上一页
      </Button>
      {tokens.map((t, i) =>
        t === "…" ? (
          <span key={`gap-${i}`} className="px-1 text-content-faint">
            …
          </span>
        ) : (
          <button
            key={t}
            type="button"
            disabled={disabled}
            onClick={() => onChange(t)}
            className={`min-w-7 cursor-pointer rounded px-1 py-0.5 text-center tabular-nums hover:bg-surface-raised disabled:cursor-not-allowed ${
              t === page
                ? "bg-primary/15 font-medium text-primary"
                : "text-content-muted hover:text-content"
            }`}
          >
            {t}
          </button>
        )
      )}
      <Button
        size="small"
        type="text"
        disabled={disabled || page >= pages}
        onClick={() => onChange(page + 1)}
      >
        下一页
      </Button>
      <Button
        size="small"
        type="text"
        disabled={disabled || page >= pages}
        onClick={() => onChange(pages)}
      >
        末页
      </Button>
      {pages > 7 && (
        <input
          onChange={(e) => {
            const v = e.target.value.replace(/[^\d]/g, "");
            e.target.value = v;
          }}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            const p = Number((e.target as HTMLInputElement).value);
            if (p >= 1) onChange(Math.min(p, pages));
            (e.target as HTMLInputElement).value = "";
          }}
          placeholder="跳页"
          title="输入页码后回车跳转"
          className="ml-1 h-6 w-14 rounded border border-line bg-surface-panel px-1.5 text-xs tabular-nums text-content outline-none placeholder:text-content-faint focus:border-primary"
        />
      )}
    </div>
  );
}
