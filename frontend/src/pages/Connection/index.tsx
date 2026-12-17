import { useMemo, useState, useEffect } from "react";
import { useNavigate } from "react-router-dom";
import {
  Plus,
  Database,
  Trash2,
  Play,
  Pencil,
  PlugZap,
  LayoutGrid,
  Rows3,
  Loader2,
} from "lucide-react";
import { App, Button, Segmented, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import { useDeleteConnection } from "../../hooks/useConnections";
import { CONN_TYPE_OPTIONS } from "../../api/client";
import { testConnection } from "../../api/connections";
import type { ConnConfig } from "../../types";
import PageHeader from "../../components/ui/PageHeader";
import StatTile from "../../components/ui/StatTile";
import EmptyState from "../../components/ui/EmptyState";
import { typeMeta, connIconType } from "../../components/ui/typeMeta";
import BrandIcon from "../../components/ui/BrandIcon";
import { cn } from "../../lib/cn";
import { connAddr } from "../../lib/connAddr";
import { onPrefChange, prefGet, PREF_KEYS, setPref } from "../../stores/prefsStore";



/** 列表分组的展示顺序（与侧栏一致） */
const GROUP_ORDER: { key: string; label: string; match: string[] }[] = [
  { key: "database", label: "数据库", match: ["database", "mysql", "postgresql", "dm"] },
  { key: "cache", label: "缓存", match: ["redis"] },
  { key: "doc", label: "文档库", match: ["mongodb"] },
  { key: "search", label: "检索", match: ["elasticsearch"] },
  { key: "mq", label: "消息队列", match: ["mq", "kafka", "rabbitmq"] },
  { key: "coord", label: "协调服务", match: ["zookeeper"] },
  { key: "remote", label: "远程", match: ["ssh"] },
];

const VIEW_KEY = PREF_KEYS.connectionsView;

export default function ConnectionPage() {
  const { message } = App.useApp();
  const { connections } = useConnectionStore();
  const dark = useThemeStore((s) => s.dark);
  const deleteConn = useDeleteConnection();
  const navigate = useNavigate();
  const [testing, setTesting] = useState<string | null>(null);
  // 磁贴（默认）：所有连接等权重的图标格子；卡片：带操作区的详情卡
  const [view, setView] = useState<"tile" | "card">(() =>
    prefGet(VIEW_KEY) === "card" ? "card" : "tile"
  );
  // 服务端偏好到达 / 换账号后同步视图
  useEffect(() => onPrefChange(VIEW_KEY, (v) => setView(v === "card" ? "card" : "tile")), []);

  // 列表由 AppLayout 的 useConnectionsQuery 统一拉取并镜像进 store，这里不再单独取数

  const groups = useMemo(
    () =>
      GROUP_ORDER.map((g) => ({
        ...g,
        items: connections.filter(
          (c) => g.match.includes(c.category ?? "") || g.match.includes(c.type ?? "")
        ),
      })).filter((g) => g.items.length > 0),
    [connections]
  );

  const stats = useMemo(() => {
    const count = (keys: string[]) =>
      connections.filter(
        (c) => keys.includes(c.category ?? "") || keys.includes(c.type ?? "")
      ).length;
    return {
      total: connections.length,
      domains: groups.length,
      dbs: count(["database", "mysql", "postgresql", "dm"]),
      mid: count(["redis", "mongodb", "elasticsearch", "mq", "kafka", "rabbitmq", "zookeeper"]),
      remote: count(["ssh"]),
    };
  }, [connections, groups.length]);

  // 磁贴视图不分组：全部连接同一层级，只按域顺序排，域名作角注
  const ordered = useMemo(() => {
    const rank: Record<string, number> = {};
    GROUP_ORDER.forEach((g, i) => g.match.forEach((m) => (rank[m] = i)));
    return [...connections].sort(
      (a, b) =>
        (rank[a.category ?? a.type] ?? rank[a.type ?? ""] ?? 99) -
          (rank[b.category ?? b.type] ?? rank[b.type ?? ""] ?? 99) ||
        a.name.localeCompare(b.name)
    );
  }, [connections]);

  const changeView = (v: string | number) => {
    const next = v === "card" ? "card" : "tile";
    setView(next);
    setPref(VIEW_KEY, next);
  };

  // 新建：先弹窗选择类型，再跳转独立页面
  const openCreate = () => navigate("/connections/new");
  const openEdit = (c: ConnConfig) => navigate(`/connections/${c.id}/edit`);

  const handleDelete = (id: string) => {
    deleteConn.mutate(id, {
      onSuccess: () => message.success("已删除"),
      onError: (e: any) => message.error(e?.response?.data?.error || "删除失败"),
    });
  };

  const handleTest = (cfg: ConnConfig) => {
    setTesting(cfg.id);
    testConnection(cfg)
      .then((r) => {
        if (r.success) message.success("连接成功");
        else message.error(r.message || "连接失败");
      })
      .catch(() => message.error("测试失败：引擎未就绪或目标地址不可达"))
      .finally(() => setTesting(null));
  };

  /** 磁贴上的小图标按钮：阻止冒泡，避免触发整块打开 */
  const iconAction = (
    label: string,
    icon: React.ReactNode,
    onClick: () => void,
    danger = false
  ) => (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={(e) => {
        e.stopPropagation();
        onClick();
      }}
      className={cn(
        "flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint transition-colors",
        danger ? "hover:bg-danger/10 hover:text-danger" : "hover:bg-surface-sunken hover:text-content"
      )}
    >
      {icon}
    </button>
  );

  /** 磁贴：所有连接同级、同一尺寸，图标当主角；域只作右上角注脚 */
  const tile = (c: ConnConfig) => {
    const meta = typeMeta(connIconType(c));
    const open = () => navigate(`/${meta.route}/${c.id}`);
    const domainLabel =
      GROUP_ORDER.find((g) => g.match.includes(c.category || c.type))?.label ?? "";
    return (
      <div
        key={c.id}
        role="button"
        tabIndex={0}
        onClick={open}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            open();
          }
        }}
        className="group relative flex cursor-pointer flex-col gap-3 rounded-lg border border-line bg-surface-panel p-3 transition-[border-color,box-shadow,transform] duration-150 hover:-translate-y-px hover:border-primary/45 hover:shadow-panel focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
      >
        <div className="flex items-start justify-between">
          <span
            className="flex h-10 w-10 items-center justify-center rounded-lg"
            style={{ background: `${dark ? meta.colorDark : meta.color}26` }}
          >
            <BrandIcon type={connIconType(c)} size={26} />
          </span>
          <div className="flex items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100">
            {iconAction(
              "测试连通性",
              testing === c.id ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <PlugZap className="h-3.5 w-3.5" />
              ),
              () => handleTest(c)
            )}
            {iconAction("编辑", <Pencil className="h-3.5 w-3.5" />, () => openEdit(c))}
            {iconAction("删除", <Trash2 className="h-3.5 w-3.5" />, () => handleDelete(c.id), true)}
          </div>
        </div>

        <div className="min-w-0">
          <div className="flex items-baseline gap-2">
            <span
              className="truncate text-[13px] font-medium leading-5 text-content"
              title={c.name}
            >
              {c.name}
            </span>
            <span className="ml-auto shrink-0 text-[10px] leading-4 text-content-faint">
              {domainLabel}
            </span>
          </div>
          <div className="truncate font-mono text-[11px] leading-4 text-content-faint">
            {connAddr(c)}
          </div>
        </div>
      </div>
    );
  };

  const card = (c: ConnConfig) => {
    const meta = typeMeta(connIconType(c));
    const open = () => navigate(`/${meta.route}/${c.id}`);
    return (
      <div
        key={c.id}
        role="button"
        tabIndex={0}
        onClick={open}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            open();
          }
        }}
        className="group relative flex cursor-pointer flex-col rounded-lg border border-line bg-surface-panel p-3 transition-[border-color,box-shadow] duration-150 hover:border-primary/45 hover:shadow-panel focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
      >
        <div className="flex items-start gap-2.5">
          <span
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md"
            style={{ background: `${meta.color}18` }}
          >
            <BrandIcon type={connIconType(c)} size={20} />
          </span>
          <div className="min-w-0 flex-1">
            <h3 className="truncate text-[13px] font-medium text-content" title={c.name}>
              {c.name}
            </h3>
            <p className="mt-0.5 truncate font-mono text-[11px] text-content-faint">
              {connAddr(c)}
            </p>
          </div>
          <div className="flex shrink-0 gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100">
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                openEdit(c);
              }}
              className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-content"
              aria-label="编辑连接"
              title="编辑"
            >
              <Pencil className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                handleDelete(c.id);
              }}
              className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-danger/10 hover:text-danger"
              aria-label="删除连接"
              title="删除"
            >
              <Trash2 className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>

        <div className="mt-2 flex flex-wrap items-center gap-1">
          <Tag bordered={false} style={{ color: meta.color, background: `${meta.color}14` }}>
            {CONN_TYPE_OPTIONS.find((o) => o.value === c.type)?.label ?? c.type}
          </Tag>
          {c.group && <Tag bordered={false}>{c.group}</Tag>}
        </div>

        <div className="mt-3 flex items-center gap-1.5 border-t border-line-subtle pt-2.5">
          <Button
            size="small"
            type="primary"
            icon={<Play className="h-3 w-3" />}
            onClick={(e) => {
              e.stopPropagation();
              open();
            }}
          >
            打开
          </Button>
          <Button
            size="small"
            icon={<PlugZap className="h-3 w-3" />}
            loading={testing === c.id}
            onClick={(e) => {
              e.stopPropagation();
              handleTest(c);
            }}
          >
            测试
          </Button>
        </div>
      </div>
    );
  };

  return (
    <div className="pb-8">
      <PageHeader
        title="连接管理"
        description="数据库、缓存、消息与远程资源的统一入口，配置加密存储"
        extra={
          <div className="flex items-center gap-2">
            <Segmented
              size="small"
              value={view}
              onChange={changeView}
              options={[
                { value: "tile", icon: <LayoutGrid className="h-3.5 w-3.5" /> },
                { value: "card", icon: <Rows3 className="h-3.5 w-3.5" /> },
              ]}
            />
            <Button type="primary" icon={<Plus className="h-3.5 w-3.5" />} onClick={openCreate}>
              新建连接
            </Button>
          </div>
        }
      />

      <div className="px-5">
        {connections.length === 0 ? (
          <div className="omni-panel omni-dots">
            <EmptyState
              icon={<Database className="h-4 w-4" />}
              title="还没有连接配置"
              description="新建一个连接后，它会出现在左侧栏里，点一下就能进入对应的工作台。"
              action={
                <Button type="primary" ghost onClick={openCreate}>
                  创建第一个连接
                </Button>
              }
            />
          </div>
        ) : (
          <>
            <div className="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
              <StatTile
                large
                label="连接总数"
                value={stats.total}
                hint={`覆盖 ${stats.domains} 个能力域`}
              />
              <StatTile large label="数据库" value={stats.dbs} hint="MySQL / PostgreSQL / 达梦" />
              <StatTile large label="缓存与消息" value={stats.mid} hint="Redis / Mongo / ES / MQ / ZK" />
              <StatTile large label="远程登录" value={stats.remote} hint="SSH / SFTP" />
            </div>

            {view === "tile" ? (
              <div className="mt-6 grid gap-2.5 [grid-template-columns:repeat(auto-fill,minmax(180px,1fr))]">
                {ordered.map(tile)}
              </div>
            ) : (
              <div className="mt-6 space-y-6">
                {groups.map((g) => (
                  <section key={g.key}>
                    <div className="mb-2.5 flex items-center gap-2">
                      <span className="text-[11px] font-medium uppercase tracking-[0.08em] text-content-faint">
                        {g.label}
                      </span>
                      <span className="font-mono text-[10px] text-content-faint">
                        {g.items.length}
                      </span>
                      <span className="h-px flex-1 bg-line-subtle" />
                    </div>
                    <div className="grid grid-cols-1 gap-2.5 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
                      {g.items.map(card)}
                    </div>
                  </section>
                ))}
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}