import type { ReactNode } from "react";

/**
 * 页面级标题区。所有页面的标题/说明/右侧操作统一走这里，
 * 保证 8 个能力域的视觉节奏一致（15px 标题 + 12px 说明 + 右对齐操作）。
 */
export default function PageHeader({
  title,
  description,
  badge,
  extra,
  icon,
  leading,
}: {
  title: ReactNode;
  description?: ReactNode;
  badge?: ReactNode;
  extra?: ReactNode;
  icon?: ReactNode;
  /** 标题左侧的导航位（返回按钮等），与标题同基线对齐 */
  leading?: ReactNode;
}) {
  return (
    <div className="flex items-start justify-between gap-4 px-5 pb-4 pt-5">
      <div className="flex min-w-0 items-start gap-2.5">
        {leading}
        {icon && (
          <span className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-primary-subtle text-primary">
            {icon}
          </span>
        )}
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <h1 className="truncate text-[15px] font-semibold leading-7 tracking-tight text-content">
              {title}
            </h1>
            {badge}
          </div>
          {description && (
            <p className="mt-0.5 text-xs leading-5 text-content-muted">{description}</p>
          )}
        </div>
      </div>
      {extra && <div className="flex shrink-0 items-center gap-2">{extra}</div>}
    </div>
  );
}