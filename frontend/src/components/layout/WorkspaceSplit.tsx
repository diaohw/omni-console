import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { cn } from "../../lib/cn";

type ResizableAsideProps = {
  children: ReactNode;
  /** 默认宽度，px */
  defaultWidth?: number;
  minWidth?: number;
  maxWidth?: number;
  /** 宽度持久化的 localStorage key，不传则不记忆 */
  persistKey?: string;
  /** 父容器宽度低于该值时自动收起，默认 820 */
  collapseBelow?: number;
  /** 内容区样式（内边距等），原来的 aside className 搬到这里 */
  className?: string;
  /** 不画右侧分隔线和背景色（内容本身就是独立卡片时用） */
  flush?: boolean;
};

/**
 * 可拖拽、可折叠、可记忆宽度、窄容器自动收起的左侧栏。
 *
 * 之前各能力域页各写一份死宽度的 `w-64 shrink-0` aside：
 * 内嵌浏览器 556px 视口下 侧栏 228 + aside 256 一相加，Monaco 只剩 71px。
 * 这里统一住：宽度可拖（min/max 夹紧）、可点按钮收起、
 * 容器变窄自动收起、双击分隔条回到默认宽度。
 *
 * 用法就是把原来的 `<aside className="w-72 shrink-0 overflow-auto border-r ...">` 换成
 * `<ResizableAside defaultWidth={288} persistKey="…" className="py-1">`，内容不用动。
 */
export function ResizableAside({
  children,
  defaultWidth = 256,
  minWidth = 180,
  maxWidth = 460,
  persistKey,
  collapseBelow = 820,
  className,
  flush = false,
}: ResizableAsideProps) {
  const [width, setWidth] = useState(() => {
    if (!persistKey) return defaultWidth;
    const raw = Number(localStorage.getItem(persistKey));
    return Number.isFinite(raw) && raw >= minWidth && raw <= maxWidth ? raw : defaultWidth;
  });
  const [userCollapsed, setUserCollapsed] = useState(false);
  const [autoCollapsed, setAutoCollapsed] = useState(false);
  // 窄容器下用户手动展开的临时意图，优先级高于自动判定；跨断点时清空
  const [override, setOverride] = useState<boolean | null>(null);
  const [dragging, setDragging] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  const clamp = useCallback(
    (v: number) => Math.min(Math.max(v, minWidth), maxWidth),
    [minWidth, maxWidth]
  );

  // 窄容器自动收起：窗口被拖小或在 iframe 里预览时，不靠用户自己点
  useEffect(() => {
    const el = ref.current;
    const parent = el?.parentElement;
    if (!parent) return;
    const ro = new ResizeObserver((entries) => {
      const w = entries[0]?.contentRect.width ?? 0;
      setAutoCollapsed(w > 0 && w < collapseBelow);
    });
    ro.observe(parent);
    return () => ro.disconnect();
  }, [collapseBelow]);

  useEffect(() => {
    setOverride(null);
  }, [autoCollapsed]);

  const collapsed = override ?? (userCollapsed || autoCollapsed);

  const commit = (v: number) => {
    if (persistKey) localStorage.setItem(persistKey, String(v));
  };

  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (collapsed) return;
    e.preventDefault();
    const startX = e.clientX;
    const startW = width;
    e.currentTarget.setPointerCapture(e.pointerId);
    setDragging(true);

    let latest = startW;
    const move = (ev: PointerEvent) => {
      latest = clamp(startW + ev.clientX - startX);
      setWidth(latest);
    };
    const up = () => {
      setDragging(false);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      document.body.style.cursor = "";
      // 拖拽结束再落盘，避免每帧写 localStorage
      commit(latest);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    document.body.style.cursor = "col-resize";
  };

  return (
    <div
      ref={ref}
      style={{ width: collapsed ? 0 : width }}
      className={cn(
        "relative min-w-0 shrink-0",
        !dragging && "transition-[width] duration-150 ease-out",
        flush ? "border-0" : collapsed ? "border-r-0" : "border-r border-line bg-surface-panel"
      )}
    >
      {/* 裁切层跟随外层宽度（收起时归零），内层内容保持固定宽度不重排；
          分隔条在裁切层外面，收起到 0 宽时仍可点开 */}
      <div style={{ width: "100%" }} className="h-full overflow-hidden">
        <div
          style={{ width }}
          aria-hidden={collapsed}
          className={cn("h-full overflow-auto", className, collapsed && "invisible")}
        >
          {children}
        </div>
      </div>

      <div
        role="separator"
        aria-orientation="vertical"
        aria-label="调整左栏宽度"
        tabIndex={0}
        onPointerDown={onPointerDown}
        onDoubleClick={() => {
          setWidth(defaultWidth);
          commit(defaultWidth);
        }}
        onKeyDown={(e) => {
          if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
          e.preventDefault();
          const next = clamp(width + (e.key === "ArrowLeft" ? -16 : 16));
          setWidth(next);
          commit(next);
        }}
        className={cn(
          "group absolute inset-y-0 -right-[3px] z-10 flex w-[6px] cursor-col-resize items-start justify-center outline-none",
          "before:absolute before:inset-y-0 before:left-1/2 before:w-px before:-translate-x-1/2 before:bg-transparent before:transition-colors",
          "hover:before:bg-primary/60 focus-visible:before:bg-primary",
          dragging && "before:bg-primary"
        )}
      >
        <button
          type="button"
          onPointerDown={(e) => e.stopPropagation()}
          onClick={() => {
            const next = !collapsed;
            // 窄容器下只改本次会话的临时状态，不改用户拖出来的宽度偏好
            if (autoCollapsed) setOverride(next);
            else setUserCollapsed(next);
          }}
          title={collapsed ? "展开左栏" : "收起左栏"}
          aria-label={collapsed ? "展开左栏" : "收起左栏"}
          className={cn(
            "absolute top-1/2 flex h-6 w-4 -translate-y-1/2 cursor-pointer items-center justify-center rounded-full border border-line bg-surface-panel text-content-faint shadow-panel transition-opacity",
            "opacity-0 group-hover:opacity-100 focus-visible:opacity-100 hover:text-content",
            collapsed && "opacity-100"
          )}
        >
          {collapsed ? <ChevronRight className="h-3 w-3" /> : <ChevronLeft className="h-3 w-3" />}
        </button>
      </div>
    </div>
  );
}

type WorkspaceSplitProps = ResizableAsideProps & {
  /** 左栏内容 */
  left: ReactNode;
};

/** 两栏工作区：左栏用 ResizableAside，右栏占满剩余宽度。 */
export default function WorkspaceSplit({ left, children, ...aside }: WorkspaceSplitProps) {
  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 gap-2">
      <ResizableAside {...aside}>{left}</ResizableAside>
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">{children}</div>
    </div>
  );
}