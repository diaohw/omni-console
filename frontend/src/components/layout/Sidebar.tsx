import { useEffect, useMemo, useState, type ReactNode } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { App, Dropdown, Input, Modal, Tooltip, TreeSelect } from "antd";
import type { MenuProps } from "antd";
import {
  Boxes,
  ChevronDown,
  ChevronRight,
  ChevronsLeft,
  ChevronsRight,
  Database,
  Folder,
  FolderInput,
  FolderPlus,
  MoreHorizontal,
  Pencil,
  Plug,
  Plus,
  Settings,
  Sun,
  Moon,
  Trash2,
} from "lucide-react";
import { useConnectionStore } from "../../stores/connectionStore";
import { useConnectionsQuery, useUpdateConnection } from "../../hooks/useConnections";
import { useThemeStore } from "../../stores/themeStore";
import { typeMeta, connIconType } from "../ui/typeMeta";
import BrandIcon from "../ui/BrandIcon";
import { listGroups, createGroup, updateGroup, deleteGroup, reorderGroups } from "../../api/groups";
import { queryKeys } from "../../api/queryClient";
import { toastError } from "../../lib/toast";
import type { ConnConfig, GroupInfo } from "../../types";
import { cn } from "../../lib/cn";

const COLLAPSE_KEY = "omni.sidebarCollapsed";
/** 上次取到的分组结构：首屏先按它渲染，避免等 /groups 回来时先把连接平铺一遍再跳成树 */
const GROUPS_CACHE_KEY = "omni-console.sidebarGroups";
/** 默认分组在侧栏不单独占一层，归它管的连接直接平铺在根级 */
const DEFAULT_GROUP_ID = "default";

/** 平铺成 antd TreeSelect 需要的树形数据（供「移动到分组」使用） */
function buildGroupTree(
  groups: GroupInfo[],
  parentId = ""
): { value: string; title: string; children?: ReturnType<typeof buildGroupTree> }[] {
  return groups
    .filter((g) => (g.parentId ?? "") === parentId)
    .map((g) => {
      const children = buildGroupTree(groups, g.id);
      return {
        value: g.id,
        title: g.name,
        ...(children.length ? { children } : {}),
      };
    });
}

export default function Sidebar() {
  const connections = useConnectionStore((s) => s.connections);
  // 连接列表取数失败时 store 里仍是上一次成功的快照（localStorage），必须标出来
  const connQuery = useConnectionsQuery();
  const stale = connQuery.isError && connections.length > 0;
  const dark = useThemeStore((s) => s.dark);
  const toggleTheme = useThemeStore((s) => s.toggle);
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const qc = useQueryClient();
  const { message, modal } = App.useApp();
  const updateConn = useUpdateConnection();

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

  /* ---------------- 分组数据 ---------------- */

  const groupsQuery = useQuery({ queryKey: queryKeys.groups, queryFn: listGroups });
  // 分组结构在首屏是「刚打开就要用」的：先拿上次的缓存画树，服务端回来再校正
  const [cachedGroups, setCachedGroups] = useState<GroupInfo[]>(() => {
    try {
      const raw = localStorage.getItem(GROUPS_CACHE_KEY);
      return raw ? (JSON.parse(raw) as GroupInfo[]) : [];
    } catch {
      return [];
    }
  });
  useEffect(() => {
    if (!groupsQuery.data) return;
    setCachedGroups(groupsQuery.data);
    try {
      localStorage.setItem(GROUPS_CACHE_KEY, JSON.stringify(groupsQuery.data));
    } catch {
      // 存储不可用就只用内存
    }
  }, [groupsQuery.data]);
  const groups = groupsQuery.data ?? cachedGroups;
  const groupsFailed = groupsQuery.isError;

  // 折叠中的分组（默认全展开）
  const [closedGroups, setClosedGroups] = useState<Record<string, boolean>>({});
  const [groupModal, setGroupModal] = useState<{
    open: boolean;
    parentId: string;
    editId?: string;
    name: string;
  }>({ open: false, parentId: "", name: "" });
  const [savingGroup, setSavingGroup] = useState(false);

  const [moveTarget, setMoveTarget] = useState<ConnConfig | null>(null);
  const [moveGroupId, setMoveGroupId] = useState<string>("default");
  const [moving, setMoving] = useState(false);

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

  const submitMove = () => {
    if (!moveTarget) return;
    const target = groups.find((g) => g.id === moveGroupId);
    setMoving(true);
    updateConn
      .mutateAsync({ ...moveTarget, groupId: moveGroupId, group: target?.name ?? "" })
      .then(() => {
        message.success(`已移动到「${target?.name ?? "未分组"}」`);
        setMoveTarget(null);
      })
      .catch((e) => {
        toastError(e);
        message.error(e?.response?.data?.error || "移动失败");
      })
      .finally(() => setMoving(false));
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
            { key: "open", label: "打开" },
            { key: "edit", label: "编辑连接" },
            { key: "move", label: "移动到分组", icon: <FolderInput className="h-3.5 w-3.5" /> },
          ],
          onClick: ({ key, domEvent }) => {
            domEvent.stopPropagation();
            if (key === "open") navigate(`/${meta.route}/${c.id}`);
            else if (key === "edit") navigate(`/connections/${c.id}/edit`);
            else if (key === "move") {
              setMoveGroupId(c.groupId || "default");
              setMoveTarget(c);
            }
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
    const open = !closedGroups[g.id];
    // 顺序直接用后端返回（ORDER BY sort_order），子分组同理
    const children = siblingsOf(g.id);
    const items = connsOf(g.id);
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
            {rootGroups.map((g) => renderGroup(g, 0))}

            {rootGroups.length > 0 && rootConns.length > 0 && (
              <div className="mx-1 my-1.5 border-t border-line/60" />
            )}

            {rootConns.length > 0 && (
              <div className="space-y-0.5">{rootConns.map((c) => connButton(c, 0))}</div>
            )}

            {groupsFailed && connections.length === 0 && (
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

      {/* 移动到分组 */}
      <Modal
        open={!!moveTarget}
        title={`移动连接「${moveTarget?.name ?? ""}」`}
        onCancel={() => setMoveTarget(null)}
        onOk={submitMove}
        okText="移动"
        confirmLoading={moving}
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <TreeSelect
            value={moveGroupId}
            treeData={buildGroupTree(groups)}
            treeDefaultExpandAll
            onChange={(v) => setMoveGroupId(v as string)}
            style={{ width: "100%" }}
          />
          <p className="text-xs text-content-faint">
            当前分组：
            {groups.find((x) => x.id === (moveTarget?.groupId || "default"))?.name ?? "未分组"}
          </p>
        </div>
      </Modal>
    </aside>
  );
}
