import type { ReactNode } from "react";
import { ChevronRight, Link2 } from "lucide-react";
import type { ConnConfig } from "../../types";
import { typeMeta, connIconType } from "./typeMeta";
import BrandIcon from "./BrandIcon";
import { cn } from "../../lib/cn";
import { connAddr } from "../../lib/connAddr";

/**
 * 连接条：能力域页面顶部的统一头。
 * 左：域图标 + 连接名 + 类型标签；中：host:port（等宽）；右：页面自己的操作。
 * 传了 onTitleClick 时连接名可点，用于回到该连接的首页（如 ES 的集群概览）。
 */
export default function ConnBar({
  conn,
  extra,
  children,
  className,
  onTitleClick,
  titleHint = "回到该连接首页",
  path,
}: {
  conn?: ConnConfig;
  extra?: ReactNode;
  children?: ReactNode;
  className?: string;
  /** 点击连接名的行为；不传则为纯文本，不改动其他能力域的表现 */
  onTitleClick?: () => void;
  titleHint?: string;
  /** 连接名后面的当前位置（如当前索引名），配合 onTitleClick 形成「连接 › 对象」的层级感 */
  path?: string;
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
        {onTitleClick ? (
          <button
            type="button"
            title={titleHint}
            onClick={onTitleClick}
            className="max-w-[260px] cursor-pointer truncate rounded px-0.5 underline-offset-2 hover:bg-surface-raised hover:underline"
          >
            {conn.name}
          </button>
        ) : (
          <span className="max-w-[260px] truncate">{conn.name}</span>
        )}
        {path && (
          <>
            <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-faint" />
            <span className="max-w-[220px] truncate font-mono text-[12px] font-normal text-content-muted">
              {path}
            </span>
          </>
        )}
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