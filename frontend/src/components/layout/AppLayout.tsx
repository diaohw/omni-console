import { useMemo } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { ChevronRight } from "lucide-react";
import GlobalSearch from "./GlobalSearch";
import Sidebar from "./Sidebar";
import { useConnectionStore } from "../../stores/connectionStore";
import { useConnectionsQuery } from "../../hooks/useConnections";
import { ROUTE_LABEL, typeMeta, connIconType } from "../ui/typeMeta";
import BrandIcon from "../ui/BrandIcon";
import { connAddr } from "../../lib/connAddr";

/** 顶栏：面包屑（域 / 连接）+ 全局搜索。导航在左侧栏，这里只放上下文与检索。 */
export default function AppLayout() {
  const connections = useConnectionStore((s) => s.connections);
  const { pathname } = useLocation();

  // 全应用唯一的连接列表取数点：结果镜像进 zustand，其余页面同步读取
  useConnectionsQuery();

  const [, route, id] = pathname.split("/");
  const conn = useMemo(() => connections.find((c) => c.id === id), [connections, id]);

  const domain = ROUTE_LABEL[route ?? ""] ?? "";
  const meta = conn ? typeMeta(connIconType(conn)) : null;

  return (
    <div className="flex h-screen overflow-hidden bg-surface text-content">
      <Sidebar />

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-11 shrink-0 items-center gap-2 border-b border-line bg-surface-panel px-4">
          <nav className="flex min-w-0 items-center gap-1 overflow-hidden whitespace-nowrap text-[12px]">
            <span className="hidden min-[720px]:inline text-content-faint">控制台</span>
            {domain && (
              <>
                <ChevronRight className="h-3 w-3 shrink-0 text-content-faint/70" />
                <span className={conn ? "text-content-muted" : "font-medium text-content"}>
                  {domain}
                </span>
              </>
            )}
            {conn && (
              <>
                <ChevronRight className="h-3 w-3 shrink-0 text-content-faint/70" />
                {meta && <BrandIcon type={conn ? connIconType(conn) : undefined} size={14} />}
                <span className="truncate font-medium text-content">{conn.name}</span>
                <span className="ml-1 hidden truncate font-mono text-[11px] text-content-faint min-[900px]:inline">
                  {connAddr(conn)}
                </span>
              </>
            )}
          </nav>

          <div className="ml-auto flex w-[280px] min-w-[120px] max-w-[38%] shrink items-center">
            <GlobalSearch />
          </div>
        </header>

        <main className="min-h-0 min-w-0 flex-1 overflow-auto">
          <Outlet />
        </main>
      </div>
    </div>
  );
}