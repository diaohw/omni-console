import type { ReactNode } from "react";
import { Link2 } from "lucide-react";
import type { ConnConfig } from "../../types";
import { typeMeta, connIconType } from "./typeMeta";
import BrandIcon from "./BrandIcon";
import { cn } from "../../lib/cn";
import { connAddr } from "../../lib/connAddr";

/**
 * 连接条：能力域页面顶部的统一头。
 * 左：域图标 + 连接名 + 类型标签；中：host:port（等宽）；右：页面自己的操作。
 * 点连接名回到该域的连接列表位置（连接管理），符合“先选连接再操作”的心智。
 */
export default function ConnBar({
  conn,
  extra,
  children,
  className,
}: {
  conn?: ConnConfig;
  extra?: ReactNode;
  children?: ReactNode;
  className?: string;
}) {
  if (!conn) return null;
  const meta = typeMeta(connIconType(conn));

  return (
    <div
      className={cn(
        "flex h-11 shrink-0 items-center gap-2.5 border-b border-line bg-surface-panel px-3",
        className
      )}
    >
      <span
        className="flex h-6 w-6 shrink-0 items-center justify-center rounded"
        style={{ background: `${meta.color}18` }}
      >
        <BrandIcon type={connIconType(conn)} size={16} />
      </span>
      <span className="flex min-w-0 items-center gap-1.5 text-[13px] font-medium text-content">
        <span className="max-w-[260px] truncate">{conn.name}</span>
      </span>
      <span className="flex items-center gap-1 font-mono text-[11px] text-content-faint">
        <Link2 className="h-3 w-3" />
        {connAddr(conn)}
      </span>
      {children}
      {extra && <div className="ml-auto flex items-center gap-1.5">{extra}</div>}
    </div>
  );
}