import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { App, Dropdown, Input, Modal, Tooltip } from "antd";
import type { InputRef, MenuProps } from "antd";
import {
  Boxes,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronsLeft,
  ChevronsRight,
  Database,
  Folder,
  FolderPlus,
  LogOut,
  MoreHorizontal,
  Pencil,
  Plug,
  Plus,
  Search,
  Settings,
  Sun,
  Moon,
  Trash2,
  UserRound,
} from "lucide-react";
import { useConnectionStore } from "../../stores/connectionStore";
import { useAuthStore, hasToken } from "../../stores/authStore";
import { logout as apiLogout } from "../../api/auth";
import { useConnectionsQuery, useUpdateConnection } from "../../hooks/useConnections";
import { useThemeStore } from "../../stores/themeStore";
import { onPrefChange, prefGet, PREF_KEYS, setPref } from "../../stores/prefsStore";
import { typeMeta, connIconType } from "../ui/typeMeta";
import BrandIcon from "../ui/BrandIcon";
import { listGroups, createGroup, updateGroup, deleteGroup, reorderGroups } from "../../api/groups";
import { queryKeys } from "../../api/queryClient";
import { toastError } from "../../lib/toast";
import { cn } from "../../lib/cn";
import { MI } from "../ui/menuIcons";
import type { ConnConfig, GroupInfo } from "../../types";

const COLLAPSE_KEY = PREF_KEYS.sidebarCollapsed;
/** 默认分组在侧栏不单独占一层，归它管的连接直接平铺在根级 */
const DEFAULT_GROUP_ID = "default";

export default function Sidebar() {
  const connections = useConnectionStore((s) => s.connections);
  // 连接列表以服务端为准：请求失败时这里只是本次会话上一次成功的结果，不再是跨会话快照
  const connQuery = useConnectionsQuery();
  const stale = connQuery.isError && connections.length > 0;
  const dark = useThemeStore((s) => s.dark);
  const toggleTheme = useThemeStore((s) => s.toggle);
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const qc = useQueryClient();
  const { message, modal } = App.useApp();
  const updateConn = useUpdateConnection();

  // 当前登录账号：cluster 模式用于展示身份/退出；单机模式后端会返回本机管理员
  const authUser = useAuthStore((s) => s.user);
  const refreshAuth = useAuthStore((s) => s.refresh);
  const clearAuth = useAuthStore((s) => s.clear);
  // 只有真正登录过（有 token）才展示身份与退出入口，单机模式保持原样
  const showAccount = !!authUser && hasToken();
  useEffect(() => {
    if (!authUser && hasToken()) void refreshAuth();
    // 只在首次挂载与登录态变化时拉一次
  }, [authUser, refreshAuth]);

  const [userCollapsed, setUserCollapsed] = useState(
    () => prefGet(COLLAPSE_KEY) === "1"
  );
  // 服务端偏好到达（或换账号）后同步侧栏折叠态
  useEffect(() => onPrefChange(COLLAPSE_KEY, (v) => setUserCollapsed(v === "1")), []);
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
    setPref(COLLAPSE_KEY, next ? "1" : "0");
  };

  /* ---------------- 分组数据 ---------------- */

  // 分组同样以服务端为准（query 缓存负责首屏与重取），不再落 localStorage
  const groupsQuery = useQuery({ queryKey: queryKeys.groups, queryFn: listGroups });
  const groups = groupsQuery.data ?? [];
  const groupsFailed = groupsQuery.isError;
  // 403 是权限问题，不是网络问题：不要再提示「检查引擎是否在线」，避免把人送去排查错误的方向
  const connectionsLoadError = useConnectionStore((s) => s.loadError);
  const noPermission =
    (groupsQuery.error as { response?: { status?: number } } | null)?.response?.status === 403 ||
    connectionsLoadError?.status === 403;

  // 折叠中的分组（默认全展开）
  const [closedGroups, setClosedGroups] = useState<Record<string, boolean>>({});
  const [groupModal, setGroupModal] = useState<{
    open: boolean;
    parentId: string;
    editId?: string;
    name: string;
  }>({ open: false, parentId: "", name: "" });
  const [savingGroup, setSavingGroup] = useState(false);

  // 连接过滤：搜索长在列表所在的地方，顶栏不再常驻全局搜索条
  const [connKw, setConnKw] = useState("");
  const connFilterRef = useRef<InputRef>(null);

  // Ctrl/Cmd + K 聚焦左侧过滤框
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && (e.key === "k" || e.key === "K")) {
        e.preventDefault();
        connFilterRef.current?.focus();
        connFilterRef.current?.select();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const knownGroupIds = useMemo(() => new Set(groups.map((g) => g.id)), [groups]);

  /* ---------------- 分组排序（拖拽） ----------------
   * 顺序由后端 connection_group.sort_order 持久化：拖完先本地重排（立刻见效），
   * 再 PUT /api/groups/order；失败就重新拉一次列表回滚。
   */
  const [dragId, setDragId] = useState<string | null>(null);
  // 拖到哪个分组的上半区/下半区，用于画插入线
  const [dropHint, setDropHint] = useState<{ id: string; after: boolean } | null>(null);

  const siblingsOf = (parentId: string) => groups.filter((g) => (g.parentId ?? "") === parentId);

  /** 把 dragged 插到 target 前后，落库并更新缓存 */
  const moveBeforeOrAfter = (dragged: GroupInfo, target: GroupInfo, after: boolean) => {
    const parent = target.parentId ?? "";
    const siblings = siblingsOf(parent).map((g) => g.id);
    if (!siblings.includes(dragged.id)) return;
    const ids = siblings.filter((id) => id !== dragged.id);
    let to = ids.indexOf(target.id);
    if (to < 0) return;
    to = after ? to + 1 : to;
    ids.splice(to, 0, dragged.id);

    // 乐观更新：把同父级的这些分组按新顺序写回缓存（其它层级原地不动）
    const byId = new Map(groups.map((g) => [g.id, g]));
    const positions: number[] = [];
    groups.forEach((g, i) => {
      if ((g.parentId ?? "") === parent) positions.push(i);
    });
    const next = [...groups];
    ids.forEach((id, k) => {
      const g = byId.get(id);
      if (g) next[positions[k]] = { ...g, sort: k };
    });
    qc.setQueryData(queryKeys.groups, next);

    reorderGroups(parent, ids).catch((e) => {
      toastError(e);
      message.error("保存分组顺序失败");
      void reloadGroups();
    });
  };

  const canDropOn = (draggedId: string | null, target: GroupInfo) => {
    if (!draggedId || draggedId === target.id) return false;
    const dragged = groups.find((g) => g.id === draggedId);
    if (!dragged) return false;
    return (dragged.parentId ?? "") === (target.parentId ?? "");
  };

  // 默认分组不占一层：归在 default / 没有分组的连接直接平铺在根级
  // （groupId 指向已删分组的也算根级，避免连接凭空消失）
  const rootConns = useMemo(
    () =>
      connections.filter(
        (c) => !c.groupId || c.groupId === DEFAULT_GROUP_ID || !knownGroupIds.has(c.groupId)
      ),
    [connections, knownGroupIds]
  );

  /* ---------------- 连接过滤 ---------------- */
  const kw = connKw.trim().toLowerCase();
  /** 连接命中：名称、地址、类型 */
  const hitConn = (c: ConnConfig) =>
    !kw || `${c.name} ${c.host} ${c.type}`.toLowerCase().includes(kw);
  /** 分组名命中时，组内成员全部保留 */
  const groupNameHit = (gid: string) =>
    !!kw && (groups.find((g) => g.id === gid)?.name ?? "").toLowerCase().includes(kw);
  /** 祖先分组里有名字命中的（命中组的整棵子树都算可见） */
  const groupChainHit = (gid?: string): boolean => {
    let cur = gid ?? "";
    const seen = new Set<string>();
    while (cur && !seen.has(cur)) {
      seen.add(cur);
      if (groupNameHit(cur)) return true;
      cur = groups.find((g) => g.id === cur)?.parentId ?? "";
    }
    return false;
  };
  /** 一个连接在当前过滤词下是否可见 */
  const connVisible = (c: ConnConfig) => !kw || hitConn(c) || groupChainHit(c.groupId);
  /** 子树里有没有命中，决定分组是否显示 */
  const groupHasHit = (gid: string): boolean => {
    if (groupNameHit(gid)) return true;
    if (connections.some((c) => c.groupId === gid && hitConn(c))) return true;
    return groups.filter((g) => (g.parentId ?? "") === gid).some((g) => groupHasHit(g.id));
  };
  const visibleConnCount = connections.filter(connVisible).length;

  const connsOf = (groupId: string) => connections.filter((c) => c.groupId === groupId);

  /** 含子分组在内的连接总数，用于分组右侧计数 */
  const countConns = (groupId: string): number => {
    const own = connsOf(groupId).length;
    return groups
      .filter((g) => (g.parentId ?? "") === groupId)
      .reduce((sum, g) => sum + countConns(g.id), own);
  };

  const reloadGroups = () => qc.invalidateQueries({ queryKey: queryKeys.groups });

  const openCreateGroup = (parentId: string) =>
    setGroupModal({ open: true, parentId, name: "" });
  const openRenameGroup = (g: GroupInfo) =>
    setGroupModal({ open: true, parentId: g.parentId ?? "", editId: g.id, name: g.name });
  const closeGroupModal = () => setGroupModal({ open: false, parentId: "", name: "" });

  const submitGroup = () => {
    const name = groupModal.name.trim();
    if (!name) {
      message.warning("请输入分组名称");
      return;
    }
    setSavingGroup(true);
    const action = groupModal.editId
      ? updateGroup(groupModal.editId, name)
      : createGroup(name, groupModal.parentId);
    action
      .then(() => {
        message.success(groupModal.editId ? "已重命名" : "分组已创建");
        // 新建子分组后把父分组展开，否则看不到刚建的组
        if (groupModal.parentId) {
          setClosedGroups((s) => ({ ...s, [groupModal.parentId]: false }));
        }
        closeGroupModal();
        void reloadGroups();
      })
      .catch((e) => {
        toastError(e);
        message.error(groupModal.editId ? "重命名失败" : "创建失败");
      })
      .finally(() => setSavingGroup(false));
  };

  const confirmDeleteGroup = (g: GroupInfo) => {
    if (g.id === "default") {
      message.warning("默认分组不可删除");
      return;
    }
    modal.confirm({
      title: `删除分组「${g.name}」`,
      content: "确认删除该分组？若分组下仍有子分组或连接，将无法删除。",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: () =>
        deleteGroup(g.id)
          .then(() => {
            message.success("已删除");
            void reloadGroups();
          })
          .catch((e) => {
            toastError(e);
            message.error(e?.response?.data?.error || "删除失败");
          }),
    });
  };

  /* ---------------- 移动到分组 ----------------
   * 右键菜单里直接展开分组子菜单，点哪个就移到哪个，不再弹窗选 TreeSelect。
   * 顺序沿用后端 connection_group.sort_order（同级由拖拽写入）。
   */
  const moveMenuItems = (
    parentId: string,
    currentGroup: string
  ): NonNullable<MenuProps["items"]> =>
    siblingsOf(parentId)
      .slice()
      .sort((a, b) => (a.sort ?? 0) - (b.sort ?? 0))
      .map((g) => {
        const kids = moveMenuItems(g.id, currentGroup);
        const isCurrent = g.id === currentGroup;
        return {
          key: `move:${g.id}`,
          disabled: isCurrent,
          label: (
            <span className="flex items-center gap-2">
              <span className="truncate">{g.name}</span>
              {isCurrent && <Check className="ml-auto h-3.5 w-3.5 text-primary" />}
            </span>
          ),
          ...(kids.length ? { children: kids } : {}),
        };
      });

  const moveToGroup = (c: ConnConfig, groupId: string) => {
    if ((c.groupId || DEFAULT_GROUP_ID) === groupId) return;
    const target = groups.find((g) => g.id === groupId);
    updateConn
      .mutateAsync({ ...c, groupId, group: target?.name ?? "" })
      .then(() => {
        message.success(`已移动到「${target?.name ?? "默认分组"}」`);
        // 目标分组如果折叠着就展开，让用户当场看到移动结果
        if (groupId !== DEFAULT_GROUP_ID) setClosedGroups((s) => ({ ...s, [groupId]: false }));
      })
      .catch((e) => {
        toastError(e);
        message.error(e?.response?.data?.error || "移动失败");
      });
  };

  /* ---------------- 连接行 ---------------- */

  const isActive = (c: ConnConfig) => {
    const route = typeMeta(connIconType(c)).route;
    return pathname.startsWith(`/${route}/${c.id}`);
  };

  const connButton = (c: ConnConfig, depth = 0) => {
    const meta = typeMeta(connIconType(c));
    const active = isActive(c);
    const node = (
      <button
        key={c.id}
        type="button"
        onClick={() => navigate(`/${meta.route}/${c.id}`)}
        aria-current={active ? "page" : undefined}
        style={!isCollapsed && depth > 0 ? { paddingLeft: 10 + depth * 12 } : undefined}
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

    if (isCollapsed) {
      return (
        <Tooltip key={c.id} title={c.name} placement="right">
          {node}
        </Tooltip>
      );
    }

    return (
      <Dropdown
        key={c.id}
        trigger={["contextMenu"]}
        menu={{
          items: [
            { key: "open", label: "打开", icon: MI.open },
            { key: "edit", label: "编辑连接", icon: MI.edit },
            {
              key: "move",
              label: "移动到分组",
              icon: MI.move,
              children: moveMenuItems("", c.groupId || DEFAULT_GROUP_ID),
            },
          ],
          onClick: ({ key, domEvent }) => {
            domEvent.stopPropagation();
            if (key === "open") navigate(`/${meta.route}/${c.id}`);
            else if (key === "edit") navigate(`/connections/${c.id}/edit`);
            else if (key.startsWith("move:")) moveToGroup(c, key.slice(5));
          },
        }}
      >
        {node}
      </Dropdown>
    );
  };

  /* ---------------- 分组树 ---------------- */

  const groupHeader = (g: GroupInfo, depth: number): ReactNode => {
    const open = !closedGroups[g.id];
    const total = countConns(g.id);
    const hint = dropHint?.id === g.id ? dropHint : null;
    const menuItems = [
      { key: "add", label: "新建子分组", icon: <FolderPlus className="h-3.5 w-3.5" /> },
      { key: "rename", label: "重命名", icon: <Pencil className="h-3.5 w-3.5" /> },
      { type: "divider" as const },
      {
        key: "delete",
        label: "删除分组",
        danger: true,
        icon: <Trash2 className="h-3.5 w-3.5" />,
      },
    ];
    const onMenuClick: MenuProps["onClick"] = ({ key, domEvent }) => {
      domEvent.stopPropagation();
      if (key === "add") openCreateGroup(g.id);
      else if (key === "rename") openRenameGroup(g);
      else if (key === "delete") confirmDeleteGroup(g);
    };

    return (
      <div key={`gh-${g.id}`} className="relative">
        {/* 拖拽插入位置提示 */}
        {hint && (
          <span
            className={cn(
              "pointer-events-none absolute inset-x-1 z-10 h-[2px] rounded-full bg-primary",
              hint.after ? "-bottom-px" : "-top-px"
            )}
          />
        )}
        <Dropdown trigger={["contextMenu"]} menu={{ items: menuItems, onClick: onMenuClick }}>
          <div
            draggable
            onDragStart={(e) => {
              setDragId(g.id);
              e.dataTransfer.effectAllowed = "move";
              // Firefox 需要带数据才会启动拖拽
              e.dataTransfer.setData("text/plain", g.id);
            }}
            onDragEnd={() => {
              setDragId(null);
              setDropHint(null);
            }}
            onDragOver={(e) => {
              if (!canDropOn(dragId, g)) return;
              e.preventDefault();
              const rect = e.currentTarget.getBoundingClientRect();
              setDropHint({ id: g.id, after: e.clientY > rect.top + rect.height / 2 });
            }}
            onDragLeave={() => {
              setDropHint((h) => (h?.id === g.id ? null : h));
            }}
            onDrop={(e) => {
              if (!canDropOn(dragId, g)) return;
              e.preventDefault();
              const dragged = groups.find((x) => x.id === dragId);
              const after = dropHint?.id === g.id ? dropHint.after : false;
              setDropHint(null);
              setDragId(null);
              if (dragged) moveBeforeOrAfter(dragged, g, after);
            }}
            className={cn(
              "group/gh flex w-full cursor-pointer items-center gap-1 rounded-md py-1.5 pr-1 text-[11px] font-medium text-content-muted transition-colors hover:bg-surface-raised hover:text-content",
              dragId === g.id && "opacity-50"
            )}
            style={{ paddingLeft: 6 + depth * 12 }}
            onClick={() => setClosedGroups((s) => ({ ...s, [g.id]: open }))}
            title="拖动可排序，右键可重命名"
          >
            {open ? (
              <ChevronDown className="h-3 w-3 shrink-0 text-content-faint" />
            ) : (
              <ChevronRight className="h-3 w-3 shrink-0 text-content-faint" />
            )}
            <Folder className="h-3.5 w-3.5 shrink-0 text-primary-light/80" />
            <span className="min-w-0 flex-1 truncate text-left">{g.name}</span>
            <span className="shrink-0 font-mono text-[10px] text-content-faint">{total}</span>
            {/* 右键菜单不好发现，鼠标悬停也给一个入口 */}
            <Dropdown trigger={["click"]} placement="bottomRight" menu={{ items: menuItems, onClick: onMenuClick }}>
              <button
                type="button"
                aria-label="分组操作"
                onClick={(e) => e.stopPropagation()}
                className="flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded text-content-faint opacity-0 transition-opacity hover:bg-surface-panel hover:text-content group-hover/gh:opacity-100"
              >
                <MoreHorizontal className="h-3 w-3" />
              </button>
            </Dropdown>
          </div>
        </Dropdown>
      </div>
    );
  };

  const renderGroup = (g: GroupInfo, depth: number): ReactNode => {
    // 过滤时强制展开，命中结果不藏在折叠分组里
    const open = kw ? true : !closedGroups[g.id];
    // 顺序直接用后端返回（ORDER BY sort_order），子分组同理
    const children = siblingsOf(g.id).filter((x) => !kw || groupHasHit(x.id));
    const items = connsOf(g.id).filter(connVisible);
    return (
      <div key={g.id} className={depth === 0 ? "mb-1" : undefined}>
        {groupHeader(g, depth)}
        {open && (
          <div className="space-y-0.5">
            {children.map((child) => renderGroup(child, depth + 1))}
            {items.map((c) => connButton(c, depth + 1))}
          </div>
        )}
      </div>
    );
  };

  // 「默认分组」这一层不渲染：它本身不显示，子分组也提到根级
  const rootGroups = groups.filter(
    (g) => g.id !== DEFAULT_GROUP_ID && (!g.parentId || g.parentId === DEFAULT_GROUP_ID)
  );
  const nothingToShow = connections.length === 0 && groups.length === 0;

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
        // 窄视口直接由 CSS 收成图标栏（lg 断点与上面 matchMedia 的 1024 一致），
        // 不单靠 JS 判定：390px 这种极窄窗口下侧栏不能还占 228px 把主区压没。
        isCollapsed ? "w-14" : "w-14 lg:w-[228px]"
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

      {/* 连接列表：按连接配置里的分组展示 */}
      <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-2 py-2">
        {!isCollapsed && (
          <div className="flex items-center justify-between px-1 pb-1.5">
            <span className="text-[10px] font-medium uppercase tracking-[0.1em] text-content-faint">
              连接
            </span>
            <Dropdown
              trigger={["click"]}
              placement="bottomRight"
              menu={{
                items: [
                  { key: "conn", label: "新建连接", icon: <Plug className="h-3.5 w-3.5" /> },
                  { key: "group", label: "新建分组", icon: <FolderPlus className="h-3.5 w-3.5" /> },
                ],
                onClick: ({ key }) => {
                  if (key === "conn") navigate("/connections/new?category=database");
                  else openCreateGroup("");
                },
              }}
            >
              <button
                type="button"
                aria-label="新建连接或分组"
                className="flex h-5 w-5 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-primary"
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
            </Dropdown>
          </div>
        )}

        {!isCollapsed && connections.length > 5 && (
          <div className="px-0.5 pb-1.5">
            <Input
              ref={connFilterRef}
              size="small"
              allowClear
              value={connKw}
              onChange={(e) => setConnKw(e.target.value)}
              placeholder="过滤连接（Ctrl K）"
              prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
            />
          </div>
        )}

        {stale && !isCollapsed && (
          <button
            type="button"
            onClick={() => void connQuery.refetch()}
            title="服务端未响应，当前显示的是本次会话上一次成功的结果；点击重试"
            className="mb-1.5 flex w-full cursor-pointer items-center gap-1.5 rounded-md border border-warning/30 bg-warning/5 px-2 py-1 text-left text-[11px] leading-4 text-warning"
          >
            <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" />
            <span className="min-w-0 flex-1 truncate">服务端未响应 · 点此重试</span>
          </button>
        )}

        {nothingToShow && (
          <div className={cn("px-1 py-3", isCollapsed && "hidden")}>
            <p className="text-[11px] leading-4 text-content-faint">
              还没有连接，先去「连接管理」新建一个。
            </p>
          </div>
        )}

        {/* 收起态：没有分组标题空间，全量平铺成图标 */}
        {isCollapsed ? (
          <div className="space-y-0.5">{connections.map((c) => connButton(c))}</div>
        ) : (
          <div>
            {groupsFailed && groups.length === 0 && connections.length > 0 && (
              <p className="px-2 py-1 text-[11px] leading-4 text-content-faint">
                分组信息未取到，暂按全部连接平铺显示。
              </p>
            )}
            {/* 分组优先，未配置分组 / 默认分组的连接平铺在下面 */}
            {rootGroups
              .filter((g) => !kw || groupHasHit(g.id))
              .map((g) => renderGroup(g, 0))}

            {rootGroups.length > 0 && rootConns.length > 0 && (
              <div className="mx-1 my-1.5 border-t border-line/60" />
            )}

            {rootConns.filter(connVisible).length > 0 && (
              <div className="space-y-0.5">
                {rootConns.filter(connVisible).map((c) => connButton(c, 0))}
              </div>
            )}

            {kw && visibleConnCount === 0 && (
              <p className="px-1 py-3 text-[11px] leading-4 text-content-faint">
                没有匹配的连接
              </p>
            )}

            {noPermission && connections.length === 0 && (
              <div className="px-1 py-3">
                <p className="text-[11px] leading-4 text-content-faint">
                  当前账号无权查看连接与分组，请联系管理员。
                </p>
              </div>
            )}

            {!noPermission && groupsFailed && connections.length === 0 && (
              <div className="px-1 py-3">
                <p className="text-[11px] leading-4 text-content-faint">
                  分组与连接都没取到，检查引擎是否在线。
                </p>
              </div>
            )}
          </div>
        )}
      </div>

      {/* 底部工具 */}
      <div className={cn("shrink-0 border-t border-line p-2", isCollapsed ? "space-y-1" : "space-y-0.5")}>
        {utilItem("/connections", "连接管理", Database, "/connections")}
        {utilItem("/settings", "设置", Settings, "/settings")}

        {/* 当前登录账号 + 退出（仅持有 token 时显示；单机模式不显示） */}
        {showAccount && (
          <div
            className={cn(
              "mt-1 flex items-center gap-1.5 rounded-md border border-line/60 bg-surface-raised/40 px-1.5 py-1",
              isCollapsed && "justify-center border-0 bg-transparent"
            )}
          >
            <Tooltip title={isCollapsed ? `${authUser.username}（${authUser.role === "admin" ? "管理员" : "普通用户"}）` : undefined} placement="right">
              <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-primary-subtle">
                <UserRound className="h-3 w-3 text-primary" />
              </span>
            </Tooltip>
            {!isCollapsed && (
              <div className="min-w-0 flex-1">
                <p className="truncate text-[11px] font-medium text-content">{authUser.username}</p>
                <p className="text-[10px] text-content-faint">
                  {authUser.role === "admin" ? "管理员" : "普通用户"}
                </p>
              </div>
            )}
            <Tooltip title="退出登录" placement="right">
              <button
                type="button"
                aria-label="退出登录"
                onClick={() => {
                  modal.confirm({
                    title: "退出登录？",
                    content: "退出后需要重新输入账号密码。",
                    okText: "退出",
                    onOk: async () => {
                      await apiLogout();
                      clearAuth();
                      navigate("/login");
                    },
                  });
                }}
                className="flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-danger"
              >
                <LogOut className="h-3.5 w-3.5" />
              </button>
            </Tooltip>
          </div>
        )}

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

      {/* 新建 / 重命名分组 */}
      <Modal
        open={groupModal.open}
        title={groupModal.editId ? "重命名分组" : "新建分组"}
        onCancel={closeGroupModal}
        onOk={submitGroup}
        okText={groupModal.editId ? "保存" : "创建"}
        confirmLoading={savingGroup}
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <Input
            value={groupModal.name}
            placeholder="如：生产环境"
            onChange={(e) => setGroupModal((s) => ({ ...s, name: e.target.value }))}
            onPressEnter={submitGroup}
          />
          <p className="text-xs text-content-faint">
            {groupModal.editId
              ? "仅修改名称，层级不变。"
              : groupModal.parentId
                ? `将创建在「${
                    groups.find((x) => x.id === groupModal.parentId)?.name ?? "分组"
                  }」下`
                : "将创建在根级"}
          </p>
        </div>
      </Modal>
    </aside>
  );
}
