import { useContext, useEffect, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { ChevronRight } from "lucide-react";
import type { ConnConfig } from "../../types";
import { cn } from "../../lib/cn";
import { TabPaneContext } from "../layout/TabPaneContext";

/**
 * 连接条的「剩余信息」：连接名、图标已经在上方标签栏里，
 * 这里只把标签栏没有的「当前位置（如索引名）+ 页面操作」投递到顶栏槽位，
 * 不再单独占一整行，也避免同一个连接信息出现两遍。
 *
 * 使用方式不变：<ConnBar conn={conn} extra={...} path={...} />
 * 没有 path / extra / children 时什么都不渲染（如 <ConnBar conn={conn} />）。
 *
 * KeepAlive 下所有打开的标签会同时挂载，只有激活标签才投递，
 * 否则几个页面会往同一个顶栏槽位里塞内容。
 */
export default function ConnBar({
  conn,
  extra,
  children,
  className,
  path,
}: {
  conn?: ConnConfig;
  extra?: ReactNode;
  children?: ReactNode;
  className?: string;
  /** @deprecated 回到连接首页已由顶栏标签承担；需要自定义行为请在页面里监听 omni:conn-home */
  onTitleClick?: () => void;
  titleHint?: string;
  /** 标签栏后面的当前位置（如当前索引名） */
  path?: string;
}) {
  const paneActive = useContext(TabPaneContext);
  const [slot, setSlot] = useState<HTMLElement | null>(null);

  // 顶栏先于页面渲染，挂载后再取一次槽位
  useEffect(() => {
    setSlot(document.getElementById("omni-topbar-slot"));
  }, []);

  if (!paneActive || !conn || !slot) return null;
  if (!path && !extra && !children) return null;

  return createPortal(
    <span className={cn("flex min-w-0 items-center gap-1.5", className)}>
      {path && (
        <>
          <ChevronRight className="h-3 w-3 shrink-0 text-content-faint/70" />
          <span
            title={path}
            className="max-w-[200px] truncate font-mono text-[11px] text-content-muted"
          >
            {path}
          </span>
        </>
      )}
      {(children || extra) && (
        <span className="flex min-w-0 items-center gap-1.5 border-l border-line pl-2">
          {children}
          {extra}
        </span>
      )}
    </span>,
    slot
  );
}
