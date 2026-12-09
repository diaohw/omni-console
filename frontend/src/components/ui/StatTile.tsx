import type { ReactNode } from "react";
import { cn } from "../../lib/cn";

/**
 * 指标块：数值用等宽字体 + 大字号，标签用小字号弱色。
 * 用于工作台概览、域页面顶部的统计条。
 */
export default function StatTile({
  label,
  value,
  hint,
  mono = true,
  tone = "default",
  large = false,
  className,
}: {
  label: ReactNode;
  value: ReactNode;
  hint?: ReactNode;
  mono?: boolean;
  tone?: "default" | "success" | "warning" | "danger" | "primary";
  /** 概览页用的大号数值 */
  large?: boolean;
  className?: string;
}) {
  const toneClass = {
    default: "text-content",
    success: "text-success",
    warning: "text-warning",
    danger: "text-danger",
    primary: "text-primary",
  }[tone];

  return (
    <div className={cn("omni-panel px-3 py-2.5", className)}>
      <div className="text-[11px] leading-4 text-content-muted">{label}</div>
      <div
        className={cn(
          "mt-1 truncate tracking-tight",
          large ? "text-[22px] leading-7" : "text-[17px] leading-6",
          mono && "font-mono",
          toneClass
        )}
        title={typeof value === "string" ? value : undefined}
      >
        {value}
      </div>
      {hint && <div className="mt-0.5 truncate text-[11px] text-content-faint">{hint}</div>}
    </div>
  );
}