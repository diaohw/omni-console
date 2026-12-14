import { useEffect, useMemo, useState } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { Tooltip } from "antd";
import {
  Boxes,
  ChevronsLeft,
  ChevronsRight,
  Database,
  Plus,
  Settings,
  Sun,
  Moon,
} from "lucide-react";
import { useConnectionStore } from "../../stores/connectionStore";
import { useConnectionsQuery } from "../../hooks/useConnections";
import { useThemeStore } from "../../stores/themeStore";
import { typeMeta, connIconType } from "../ui/typeMeta";
import BrandIcon from "../ui/BrandIcon";
import type { ConnConfig } from "../../types";
import { cn } from "../../lib/cn";

/** 侧栏分组顺序与标题：先库、再中间件、最后远程 */
const GROUP_ORDER: { key: string; label: string; match: string[] }[] = [
  { key: "database", label: "数据库", match: ["database", "mysql", "postgresql", "dm"] },
  { key: "cache", label: "缓存", match: ["redis"] },
  { key: "doc", label: "文档库", match: ["mongodb"] },
  { key: "search", label: "检索", match: ["elasticsearch"] },
  { key: "mq", label: "消息队列", match: ["kafka", "rabbitmq"] },
  { key: "coord", label: "协调服务", match: ["zookeeper"] },
  { key: "remote", label: "远程", match: ["ssh"] },
];

const COLLAPSE_KEY = "omni.sidebarCollapsed";

export default function Sidebar() {
  const connections = useConnectionStore((s) => s.connections);
  // 连接列表取数失败时 store 里仍是上一次成功的快照（localStorage），必须标出来
  const connQuery = useConnectionsQuery();
  const stale = connQuery.isError && connections.length > 0;
  const dark = useThemeStore((s) => s.dark);
  const toggleTheme = useThemeStore((s) => s.toggle);
  const navigate = useNavigate();
  const { pathname } = useLocation();

  const [userCollapsed, setUserCollapsed] = useState(
    () => localStorage.getItem(COLLAPSE_KEY) === "1"
  );
  // 窄窗（内嵌浏览器、分屏）自动收成图标栏，避免和页内左栏一起把主区压没
  const [narrow, setNarrow] = useState(false);
  // 窄窗下用户临时展开/收起：override 优先级高于自动判定，跨断点时清空
  const [narrowOverride, setNarrowOverride] = useState<boolean | null>(null);

  useEffect(() => {
    const mq = window.matchMedia("(max-width: 1024px)");
    const sync = () => setNarrow(mq.matches);
    sync();
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);

  useEffect(() => {
    setNarrowOverride(null);
  }, [narrow]);

  const isCollapsed = narrowOverride ?? (userCollapsed || narrow);

  const toggleCollapse = () => {
    if (narrow) {
      setNarrowOverride(!isCollapsed);
      return;
    }
    const next = !isCollapsed;
    setUserCollapsed(next);
    localStorage.setItem(COLLAPSE_KEY, next ? "1" : "0");
  };

  const groups = useMemo(() => {
    return GROUP_ORDER.map((g) => ({
      ...g,
      items: connections.filter((c) =>
        g.match.includes(c.category || c.type)
      ),
    })).filter((g) => g.items.length > 0);
  }, [connections]);

  const isActive = (c: ConnConfig) => {
    const route = typeMeta(connIconType(c)).route;
    return pathname.startsWith(`/${route}/${c.id}`);
  };

  const connButton = (c: ConnConfig) => {
    const meta = typeMeta(connIconType(c));
    const active = isActive(c);
    const node = (
      <button
        key={c.id}
        type="button"
        onClick={() => navigate(`/${meta.route}/${c.id}`)}
        aria-current={active ? "page" : undefined}
        className={cn(
          "group relative flex w-full cursor-pointer items-center rounded-md text-[13px] transition-colors duration-150",
          isCollapsed ? "h-9 justify-center" : "h-8 pl-2.5 pr-2",
          active
            ? "bg-surface-raised font-medium text-content shadow-panel ring-1 ring-line"
            : "text-content-secondary hover:bg-surface-raised hover:text-content"
        )}
      >
        {/* 当前连接：左侧品牌色竖条，比整行换色更好定位 */}
        {active && (
          <span
            className="absolute left-0 top-1/2 h-4 w-[2px] -translate-y-1/2 rounded-full"
            style={{ background: dark ? meta.colorDark : meta.color }}
          />
        )}
        <BrandIcon type={connIconType(c)} size={16} />
        {!isCollapsed && (
          <>
            <span className="ml-2 min-w-0 flex-1 truncate text-left">{c.name}</span>
            <span
              className={cn(
                "shrink-0 font-mono text-[10px] transition-opacity",
                active
                  ? "text-content-muted"
                  : "text-content-faint opacity-0 group-hover:opacity-100"
              )}
            >
              {c.port}
            </span>
          </>
        )}
      </button>
    );
    return isCollapsed ? (
      <Tooltip key={c.id} title={c.name} placement="right">
        {node}
      </Tooltip>
    ) : (
      node
    );
  };

  const utilItem = (
    to: string,
    label: string,
    Icon: typeof Database,
    activePrefix: string
  ) => {
    const active = pathname.startsWith(activePrefix);
    const node = (
      <NavLink
        to={to}
        className={cn(
          "flex items-center gap-2 rounded-md text-[13px] transition-colors duration-150",
          isCollapsed ? "h-9 justify-center" : "h-8 px-2",
          active
            ? "bg-primary-subtle font-medium text-primary"
            : "text-content-secondary hover:bg-surface-raised hover:text-content"
        )}
      >
        <Icon className="h-4 w-4 shrink-0" />
        {!isCollapsed && <span>{label}</span>}
      </NavLink>
    );
    return isCollapsed ? (
      <Tooltip key={to} title={label} placement="right">
        {node}
      </Tooltip>
    ) : (
      node
    );
  };

  return (
    <aside
      className={cn(
        "flex shrink-0 flex-col border-r border-line bg-surface-panel transition-[width] duration-200",
        isCollapsed ? "w-14" : "w-[228px]"
      )}
    >
      {/* 品牌 */}
      <div
        className={cn(
          "flex h-12 shrink-0 items-center border-b border-line",
          isCollapsed ? "justify-center px-2" : "gap-2.5 px-3"
        )}
      >
        <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md brand-gradient shadow-glow">
          <Boxes className="h-3.5 w-3.5 text-white" />
        </span>
        {!isCollapsed && (
          <div className="min-w-0 flex-1 leading-tight">
            <div className="truncate text-[13px] font-semibold tracking-tight text-content">
              Omni Console
            </div>
            <div className="truncate text-[10px] uppercase tracking-[0.12em] text-content-faint">
              unified ops
            </div>
          </div>
        )}
        <button
          type="button"
          onClick={toggleCollapse}
          aria-label={isCollapsed ? "展开侧栏" : "收起侧栏"}
          className={cn(
            "flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-content",
            isCollapsed && "hidden"
          )}
        >
          <ChevronsLeft className="h-3.5 w-3.5" />
        </button>
      </div>

      {isCollapsed && (
        <button
          type="button"
          onClick={toggleCollapse}
          aria-label="展开侧栏"
          className="mx-auto mt-2 flex h-7 w-7 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-content"
        >
          <ChevronsRight className="h-3.5 w-3.5" />
        </button>
      )}

      {/* 连接列表 */}
      <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-2 py-2">
        {!isCollapsed && (
          <div className="flex items-center justify-between px-1 pb-1.5">
            <span className="text-[10px] font-medium uppercase tracking-[0.1em] text-content-faint">
              连接
            </span>
            <button
              type="button"
              onClick={() => navigate("/connections/new?category=database")}
              aria-label="新建连接"
              className="flex h-5 w-5 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-primary"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {stale && !isCollapsed && (
          <button
            type="button"
            onClick={() => void connQuery.refetch()}
            title="连接列表来自本机缓存，服务端未响应；点击重试"
            className="mb-1.5 flex w-full cursor-pointer items-center gap-1.5 rounded-md border border-warning/30 bg-warning/5 px-2 py-1 text-left text-[11px] leading-4 text-warning"
          >
            <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" />
            <span className="min-w-0 flex-1 truncate">离线快照 · 点此重试</span>
          </button>
        )}

        {groups.length === 0 && (
          <div className={cn("px-1 py-3", isCollapsed && "hidden")}>
            <p className="text-[11px] leading-4 text-content-faint">
              还没有连接，先去「连接管理」新建一个。
            </p>
          </div>
        )}

        {groups.map((g) => (
          <div key={g.key} className="mb-1.5">
            {!isCollapsed && (
              <div className="px-1.5 pb-1 pt-1 text-[10px] font-medium uppercase tracking-[0.1em] text-content-faint">
                {g.label}
              </div>
            )}
            <div className="space-y-0.5">{g.items.map(connButton)}</div>
          </div>
        ))}
      </div>

      {/* 底部工具 */}
      <div className={cn("shrink-0 border-t border-line p-2", isCollapsed ? "space-y-1" : "space-y-0.5")}>
        {utilItem("/connections", "连接管理", Database, "/connections")}
        {utilItem("/settings", "设置", Settings, "/settings")}
        <div
          className={cn(
            "mt-1 flex items-center gap-1",
            isCollapsed ? "flex-col" : "justify-between px-1"
          )}
        >
          {!isCollapsed && (
            <span className="text-[10px] uppercase tracking-[0.1em] text-content-faint">
              v{__APP_VERSION__}
            </span>
          )}
          <Tooltip title={dark ? "切换到亮色" : "切换到深色"} placement="right">
            <button
              type="button"
              onClick={toggleTheme}
              aria-label="切换主题"
              className="flex h-7 w-7 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-content"
            >
              {dark ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
            </button>
          </Tooltip>
        </div>
      </div>
    </aside>
  );
}