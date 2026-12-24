import { useEffect, useMemo, useState } from "react";
import { Outlet, matchRoutes, renderMatches, useLocation, useNavigate } from "react-router-dom";
import { Dropdown } from "antd";
import { X } from "lucide-react";
import Sidebar from "./Sidebar";
import { useConnectionStore } from "../../stores/connectionStore";
import { useConnectionsQuery } from "../../hooks/useConnections";
import { connIconType } from "../ui/typeMeta";
import BrandIcon from "../ui/BrandIcon";
import { useTabStore } from "../../stores/tabStore";
import { pageRoutes } from "../../routes";
import { cn } from "../../lib/cn";
import { TabPaneContext } from "./TabPaneContext";
import { getAuthMode } from "../../api/auth";
import { hydratePrefs, PREF_KEYS, setPref } from "../../stores/prefsStore";
import { useThemeStore } from "../../stores/themeStore";
import { isThemeChoice } from "../../theme/palettes";
import { useSettingsStore } from "../../stores/settingsStore";
import type { NullDisplay } from "../../stores/settingsStore";
import { listActiveUnlocks, lockConnection, subscribeUnlock } from "../../api/safety";

/** 全局只读临时解锁状态：任意数据源（SQL/中间件）解锁后都可在顶栏看到并手动重新锁定。 */
function SafetyUnlockBar() {
  const [items, setItems] = useState<Array<{ connId: string; expiresAt: number }>>([]);
  const connections = useConnectionStore((s) => s.connections);
  useEffect(() => {
    const refresh = () => setItems(listActiveUnlocks());
    refresh();
    const unsub = subscribeUnlock(refresh);
    const timer = window.setInterval(refresh, 1000);
    return () => {
      unsub();
      window.clearInterval(timer);
    };
  }, []);
  if (items.length === 0) return null;
  const nearest = Math.min(...items.map((i) => i.expiresAt));
  const remain = Math.max(0, Math.ceil(nearest - Date.now() / 1000));
  const names = items
    .map((i) => connections.find((c) => c.id === i.connId)?.name ?? i.connId)
    .join("、");
  return (
    <div
      className="flex shrink-0 items-center gap-1.5 rounded-md border border-warning/40 bg-warning/10 px-2 text-[11px] text-warning"
      title={`临时解锁（剩余约 ${remain}s）：${names}`}
    >
      <span className="max-w-[180px] truncate">已临时解锁：{names}</span>
      <span>{remain}s</span>
      <button
        type="button"
        className="cursor-pointer underline underline-offset-2 hover:text-content"
        onClick={() => {
          void Promise.all(items.map((i) => lockConnection(i.connId)));
        }}
      >
        锁定
      </button>
    </div>
  );
}

/**
 * 一个标签的页面实例。KeepAlive 的关键就在这：
 * 按标签自己的路径渲染路由，非激活时保留挂载、只做不可见处理，
 * 所以切回标签时组件状态（选中项、滚动位置、编辑器内容）都还在。
 */
function CachedPane({ path, active }: { path: string; active: boolean }) {
  const matches = useMemo(() => matchRoutes(pageRoutes, path), [path]);

  return (
    <TabPaneContext.Provider value={active}>
      <div
        aria-hidden={!active}
        className={
          active
            ? "h-full"
            : "pointer-events-none invisible absolute inset-0 h-full overflow-hidden"
        }
      >
        {matches ? renderMatches(matches) : null}
      </div>
    </TabPaneContext.Provider>
  );
}

/**
 * 顶栏：已打开连接的标签栏（类似浏览器标签）。
 * 一个连接一个标签，可单独关闭、关闭其他、全部关闭；
 * 标签页常驻挂载，切换只切可见性，页面内状态不丢。
 */
export default function AppLayout() {
  const connections = useConnectionStore((s) => s.connections);
  const { pathname } = useLocation();
  const navigate = useNavigate();

  // 全应用唯一的连接列表取数点：结果镜像进 zustand，其余页面同步读取
  useConnectionsQuery();

  // 用户偏好：启动拉一次服务端整包并落到各 store；之后各 store 的改动回写服务端。
  // 只同步「偏好」，不同步当前库 / 标签 / 面板宽度这类本机会话状态。
  useEffect(() => {
    void hydratePrefs().then((v) => {
      const mode = v[PREF_KEYS.themeMode];
      // 旧版本存的是 light/dark/system，同样落在 isThemeChoice 的范围内
      if (isThemeChoice(mode)) {
        useThemeStore.getState().setMode(mode);
      }
      const pageSize = Number(v[PREF_KEYS.pageSize]);
      if (Number.isFinite(pageSize) && pageSize > 0) {
        useSettingsStore.getState().setPageSize(pageSize);
      }
      const nullDisplay = v[PREF_KEYS.nullDisplay];
      if (nullDisplay) {
        useSettingsStore.getState().setNullDisplay(nullDisplay as NullDisplay);
      }
      const insertLimit = Number(v[PREF_KEYS.copyInsertLimit]);
      if (Number.isFinite(insertLimit) && insertLimit > 0) {
        useSettingsStore.getState().setCopyInsertLimit(insertLimit);
      }
    });
  }, []);

  useEffect(() => {
    let prevMode = useThemeStore.getState().mode;
    const unTheme = useThemeStore.subscribe((s) => {
      if (s.mode !== prevMode) {
        prevMode = s.mode;
        setPref(PREF_KEYS.themeMode, s.mode);
      }
    });
    let prev = useSettingsStore.getState();
    const unSettings = useSettingsStore.subscribe((s) => {
      if (s.pageSize !== prev.pageSize) setPref(PREF_KEYS.pageSize, s.pageSize);
      if (s.nullDisplay !== prev.nullDisplay) setPref(PREF_KEYS.nullDisplay, s.nullDisplay);
      if (s.copyInsertLimit !== prev.copyInsertLimit)
        setPref(PREF_KEYS.copyInsertLimit, s.copyInsertLimit);
      prev = s;
    });
    return () => {
      unTheme();
      unSettings();
    };
  }, []);

  // 登录守卫：cluster 模式且没有 token 时先送去登录页，
  // 否则首屏会先闪一下空连接列表再被 401 弹走。
  useEffect(() => {
    let cancelled = false;
    getAuthMode()
      .then((required) => {
        if (cancelled || !required) return;
        if (!localStorage.getItem("omni.auth.token")) {
          navigate("/login", { replace: true });
        }
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [navigate]);

  const { tabs, open, setLastPath, close, closeOthers, closeAll } = useTabStore();

  const [, route, id] = pathname.split("/");
  const conn = useMemo(() => connections.find((c) => c.id === id), [connections, id]);

  // 进入某个连接就确保它有一个标签，并记住这个标签最后停在哪
  useEffect(() => {
    if (!conn || !route) return;
    open({
      id: conn.id,
      route,
      name: conn.name,
      type: conn.type,
      host: conn.host,
      port: conn.port,
    });
    setLastPath(conn.id, pathname);
  }, [conn, route, pathname, open, setLastPath]);

  const tabPath = (t: { route: string; id: string }) => `/${t.route}/${t.id}`;

  /**
   * 点标签：当前连接 → 回到该连接首页（页面有内部选中态时由 omni:conn-home 接管）；
   * 其他连接 → 切到它上次停留的路径。
   */
  const goTab = (t: { id: string; route: string; lastPath?: string }) => {
    if (t.id !== conn?.id) {
      navigate(t.lastPath || tabPath(t));
      return;
    }
    if (pathname !== tabPath(t)) {
      navigate(tabPath(t));
      return;
    }
    window.dispatchEvent(
      new CustomEvent("omni:conn-home", { cancelable: true, detail: { connId: t.id } })
    );
  };

  /** 关标签：关掉当前标签后落到右邻居，没有邻居就落到左邻居，全关就回连接管理 */
  const closeTab = (t: { id: string; route: string; lastPath?: string }) => {
    const idx = tabs.findIndex((x) => x.id === t.id);
    const rest = tabs.filter((x) => x.id !== t.id);
    close(t.id);
    if (t.id !== conn?.id) return;
    const next = rest[Math.min(Math.max(idx, 0), rest.length - 1)];
    navigate(next ? next.lastPath || tabPath(next) : "/connections");
  };

  return (
    <div className="flex h-screen overflow-hidden bg-surface text-content">
      <Sidebar />

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-10 shrink-0 items-stretch gap-1 border-b border-line bg-surface-panel pl-2 pr-3">
          <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
            {tabs.length === 0 && (
              <span className="pl-1 text-[12px] text-content-faint">
                从左侧打开一个连接，这里会多出一个标签
              </span>
            )}
            {tabs.map((t) => {
              const active = t.id === conn?.id;
              return (
                <Dropdown
                  key={t.id}
                  trigger={["contextMenu"]}
                  menu={{
                    items: [
                      { key: "close", label: "关闭" },
                      { key: "others", label: "关闭其他" },
                      { type: "divider" as const },
                      { key: "all", label: "全部关闭", danger: true },
                    ],
                    onClick: ({ key, domEvent }) => {
                      domEvent.stopPropagation();
                      if (key === "close") closeTab(t);
                      else if (key === "others") {
                        closeOthers(t.id);
                        if (!active) navigate(t.lastPath || tabPath(t));
                      } else if (key === "all") {
                        closeAll();
                        navigate("/connections");
                      }
                    },
                  }}
                >
                  <div
                    onClick={() => goTab(t)}
                    title={`${t.name} · ${t.host}:${t.port}`}
                    className={cn(
                      "group/tab flex h-[30px] shrink-0 cursor-pointer items-center gap-1.5 rounded-t-md border-b-2 px-2 text-[12px] transition-colors",
                      active
                        ? "border-primary bg-surface font-medium text-content"
                        : "border-transparent text-content-muted hover:bg-surface-raised hover:text-content"
                    )}
                  >
                    <BrandIcon type={connIconType({ type: t.type })} size={13} />
                    <span className="max-w-[140px] truncate">{t.name}</span>
                    <button
                      type="button"
                      aria-label={`关闭 ${t.name}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        closeTab(t);
                      }}
                      className={cn(
                        "flex h-4 w-4 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-sunken hover:text-content",
                        active ? "" : "opacity-0 group-hover/tab:opacity-100"
                      )}
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </div>
                </Dropdown>
              );
            })}
          </div>

          <SafetyUnlockBar />

          {/* 激活标签把自己的当前位置/操作投递到这里 */}
          <div
            id="omni-topbar-slot"
            className="flex shrink-0 items-center gap-1.5 overflow-hidden pl-1"
          />
        </header>

        <main className="relative min-h-0 min-w-0 flex-1 overflow-hidden">
          {tabs.map((t) => (
            <CachedPane
              key={t.id}
              path={t.lastPath || `/${t.route}/${t.id}`}
              active={t.id === conn?.id}
            />
          ))}
          {/* 连接管理、设置、登录后首页这类不属于某个连接的页面照常走 Outlet */}
          {!conn && (
            <div className="h-full overflow-auto">
              <Outlet />
            </div>
          )}
        </main>
      </div>
    </div>
  );
}
