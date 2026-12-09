import type { ReactNode } from "react";
import { Inbox } from "lucide-react";
import { cn } from "../../lib/cn";

/** 空态：图标 + 主文案 + 说明 + 可选操作，统一居中留白与弱色层级。 */
export default function EmptyState({
  icon,
  title,
  description,
  action,
  className,
  compact = false,
}: {
  icon?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  className?: string;
  compact?: boolean;
}) {
  return (
    <div
      className={cn(
        "flex flex-col items-center justify-center text-center",
        compact ? "py-8" : "py-16",
        className
      )}
    >
      <span className="flex h-10 w-10 items-center justify-center rounded-lg border border-line bg-surface-raised text-content-faint">
        {icon ?? <Inbox className="h-4 w-4" />}
      </span>
      <p className="mt-3 text-[13px] font-medium text-content-secondary">{title}</p>
      {description && (
        <p className="mt-1 max-w-xs text-xs leading-5 text-content-faint">{description}</p>
      )}
      {action && <div className="mt-3">{action}</div>}
    </div>
  );
}