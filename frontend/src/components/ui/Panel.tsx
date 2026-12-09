import type { ReactNode } from "react";
import { cn } from "../../lib/cn";

/**
 * 面板：所有内容区的统一容器。
 * - 有 title 时渲染 40px 高的标题条（与 omni-toolbar 同高），右侧放操作
 * - flush 时不加内边距，交给调用方（表格、编辑器、树）
 */
export default function Panel({
  title,
  extra,
  children,
  className,
  bodyClassName,
  flush = false,
  scroll = false,
}: {
  title?: ReactNode;
  extra?: ReactNode;
  children: ReactNode;
  className?: string;
  bodyClassName?: string;
  flush?: boolean;
  scroll?: boolean;
}) {
  return (
    <section className={cn("flex min-h-0 flex-col omni-panel", className)}>
      {(title || extra) && (
        <header className="flex h-10 shrink-0 items-center gap-2 border-b border-line px-3">
          <span className="text-xs font-medium text-content-secondary">{title}</span>
          {extra && <div className="ml-auto flex items-center gap-1.5">{extra}</div>}
        </header>
      )}
      <div
        className={cn(
          "min-h-0 flex-1",
          scroll && "overflow-auto",
          !flush && "p-3",
          bodyClassName
        )}
      >
        {children}
      </div>
    </section>
  );
}