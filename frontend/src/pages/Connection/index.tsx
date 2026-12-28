import { useMemo, useState, useEffect } from "react";
import { useNavigate } from "react-router-dom";
import {
  Plus,
  Database,
  Trash2,
  Pencil,
  PlugZap,
  LayoutGrid,
  Rows3,
  Loader2,
  Lock,
  Network,
  ShieldAlert,
} from "lucide-react";
import { App, Button, Modal, Segmented, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import { useDeleteConnection } from "../../hooks/useConnections";
import { CONN_TYPE_OPTIONS } from "../../api/client";
import { testConnection, listConnectionHealth, type ConnHealth } from "../../api/connections";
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
  { key: "database", label: "数据库", match: ["database", "mysql", "postgresql", "clickhouse", "dm"] },
  { key: "cache", label: "缓存", match: ["redis"] },
  { key: "doc", label: "文档库", match: ["mongodb"] },
  { key: "search", label: "检索", match: ["elasticsearch"] },
  { key: "timeseries", label: "时序数据库", match: ["timeseries", "influxdb"] },
  { key: "mq", label: "消息队列", match: ["mq", "kafka", "rabbitmq", "rocketmq", "mqtt"] },
  { key: "coord", label: "协调服务", match: ["zookeeper"] },
  { key: "remote", label: "远程", match: ["ssh"] },
];

const VIEW_KEY = PREF_KEYS.connectionsView;

export default function ConnectionPage() {
  const { message } = App.useApp();
  const { connections, loadError } = useConnectionStore();
  // 403 = 当前账号没有查看连接的权限，不能当「还没有连接」处理，
  // 否则会把用户引去「创建第一个连接」，最后还是在同一步被拒。
  const forbidden = loadError?.status === 403;
  const dark = useThemeStore((s) => s.dark);
  const deleteConn = useDeleteConnection();
  const navigate = useNavigate();
  const [testing, setTesting] = useState<string | null>(null);
  // 每条连接的在线状态：值来自服务端探活（缓存 45s），未拿到的连接不显示状态灯
  const [health, setHealth] = useState<Record<string, boolean>>({});
  // 磁贴（默认）：所有连接等权重的图标格子；卡片：按能力域分组的详情卡
  const [view, setView] = useState<"tile" | "card">(() =>
    prefGet(VIEW_KEY) === "card" ? "card" : "tile"
  );
  // 服务端偏好到达 / 换账号后同步视图
  useEffect(() => onPrefChange(VIEW_KEY, (v) => setView(v === "card" ? "card" : "tile")), []);

  // 进首页探活一次：失败的连接只点「离线」，不解释原因（工作台里再看细节）
  useEffect(() => {
    let cancelled = false;
    listConnectionHealth()
      .then((list: ConnHealth[]) => {
        if (cancelled) return;
        const next: Record<string, boolean> = {};
        list.forEach((h) => {
          if (h.known) next[h.id] = h.online;
        });
        setHealth(next);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);

  // 列表由 AppLayout 的 useConnectionsQuery 统一拉取并镜像进 store，这里不再单独取数

  // 分组按 GROUP_ORDER 顺序「首个命中」分配：一个连接只出现在一个组里
  // （InfluxDB 的 category 是 database、type 是 influxdb，逐个 filter 会让它在数据库和时序里各出现一次）
  const groups = useMemo(() => {
    type Item = (typeof connections)[number];
    const buckets = new Map<string, Item[]>(GROUP_ORDER.map((g) => [g.key, []]));
    connections.forEach((c) => {
      const hit = GROUP_ORDER.find(
        (g) => g.match.includes(c.category ?? "") || g.match.includes(c.type ?? "")
      );
      if (hit) buckets.get(hit.key)?.push(c);
    });
    return GROUP_ORDER.map((g) => ({ ...g, items: buckets.get(g.key) ?? [] })).filter(
      (g) => g.items.length > 0
    );
  }, [connections]);

  // 统计口径直接取分组结果，保证磁贴/卡片/统计三处数目永远一致
  const stats = useMemo(() => {
    const n = (key: string) => groups.find((g) => g.key === key)?.items.length ?? 0;
    return {
      total: connections.length,
      domains: groups.length,
      dbs: n("database"),
      mid: ["cache", "doc", "search", "timeseries", "mq", "coord"].reduce(
        (sum, key) => sum + n(key),
        0
      ),
      remote: n("remote"),
    };
  }, [connections, groups]);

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

  // 删除是不可撤销的破坏性操作：先弹确认，确认后才发请求。
  // 卡片上的小图标容易被误点，没有这一步会直接删掉一条线上连接。
  const handleDelete = (id: string, name: string) => {
    Modal.confirm({
      title: "删除连接",
      content: `确定删除连接「${name}」吗？删除后不可恢复。`,
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: () =>
        new Promise<void>((resolve) => {
          deleteConn.mutate(id, {
            onSuccess: () => {
              message.success("已删除");
              resolve();
            },
            onError: (e: any) => {
              message.error(e?.response?.data?.error || "删除失败");
              resolve();
            },
          });
        }),
    });
  };

  const handleTest = (cfg: ConnConfig) => {
    setTesting(cfg.id);
    testConnection(cfg)
      .then((r) => {
        setHealth((s) => ({ ...s, [cfg.id]: !!r.success }));
        if (r.success) message.success("连接成功");
        else message.error(r.message || "连接失败");
      })
      .catch(() => message.error("测试失败：引擎未就绪或目标地址不可达"))
      .finally(() => setTesting(null));
  };

  /** 卡片上的小图标按钮：阻止冒泡，避免触发整块打开 */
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
        "flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-content-faint transition-colors",
        danger ? "hover:bg-danger/10 hover:text-danger" : "hover:bg-surface-raised hover:text-content"
      )}
    >
      {icon}
    </button>
  );

  /** 卡片徽标：分组、只读、SSL、SSH 隧道、标签 */
  const badges = (c: ConnConfig) => {
    const list: React.ReactNode[] = [];
    if (c.group) {
      list.push(
        <Tag key="group" bordered={false} className="mr-0 px-1.5 py-0 text-[10px] leading-4 text-content-muted">
          {c.group}
        </Tag>
      );
    }
    if (c.readOnly) {
      list.push(
        <Tag key="ro" bordered={false} className="mr-0 px-1.5 py-0 text-[10px] leading-4 text-warning">
          只读
        </Tag>
      );
    }
    if (c.ssl?.enabled) {
      list.push(
        <span key="ssl" className="inline-flex items-center gap-1 text-[10px] leading-4 text-content-muted">
          <Lock className="h-3 w-3" />
          SSL
        </span>
      );
    }
    if (c.sshEnabled) {
      list.push(
        <span key="ssh" className="inline-flex items-center gap-1 text-[10px] leading-4 text-content-muted">
          <Network className="h-3 w-3" />
          SSH 隧道
        </span>
      );
    }
    (c.tags ?? []).forEach((t) =>
      list.push(
        <Tag key={`tag-${t}`} bordered={false} className="mr-0 px-1.5 py-0 text-[10px] leading-4 text-content-muted">
          {t}
        </Tag>
      )
    );
    return list;
  };

  /** 统一连接卡片：图标盒 + 名称/类型 + 地址 + 徽标行，悬停出操作 */
  const card = (c: ConnConfig) => {
    const meta = typeMeta(connIconType(c));
    const color = dark ? meta.colorDark : meta.color;
    const open = () => navigate(`/${meta.route}/${c.id}`);
    const typeLabel = CONN_TYPE_OPTIONS.find((o) => o.value === c.type)?.label ?? c.type;
    const badgeList = [
      <span
        key="type"
        className="shrink-0 rounded-md px-1.5 py-0.5 text-[10px] leading-3"
        style={{ color, background: `${color}14` }}
      >
        {typeLabel}
      </span>,
      ...badges(c),
    ];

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
        className="group relative flex cursor-pointer flex-col gap-3 rounded-xl border border-line bg-surface-panel p-3.5 transition-[border-color,box-shadow,transform] duration-150 hover:-translate-y-px hover:border-primary/45 hover:shadow-panel focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
      >
        <div className="flex items-start gap-3">
          <span
            className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg"
            style={{ background: `${color}1F` }}
          >
            <BrandIcon type={connIconType(c)} size={24} />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1.5">
              {health[c.id] !== undefined && (
                <span
                  className={cn(
                    "h-1.5 w-1.5 shrink-0 rounded-full",
                    health[c.id] ? "bg-success" : "bg-danger"
                  )}
                  title={health[c.id] ? "在线" : "离线"}
                  aria-label={health[c.id] ? "在线" : "离线"}
                />
              )}
              <div className="truncate text-[13px] font-medium leading-5 text-content" title={c.name}>
                {c.name}
              </div>
            </div>
            <div
              className="mt-1 truncate font-mono text-[11px] leading-4 text-content-faint"
              title={connAddr(c)}
            >
              {connAddr(c)}
            </div>
          </div>
          {/* 操作按钮绝对定位：不参与名字行布局，磁贴视图下名字才有完整宽度 */}
          <div className="absolute right-2 top-2 flex gap-0.5 rounded-md bg-surface-panel/95 opacity-0 backdrop-blur-sm transition-opacity group-hover:opacity-100 group-focus-within:opacity-100">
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
            {iconAction("删除", <Trash2 className="h-3.5 w-3.5" />, () => handleDelete(c.id, c.name), true)}
          </div>
        </div>

        {badgeList.length > 0 && (
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            {badgeList}
          </div>
        )}
      </div>
    );
  };

  return (
    <div className="pb-8">
      <PageHeader
        title="连接管理"
        description="数据库、时序、缓存、消息与远程资源的统一入口，配置加密存储"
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
            <Button type="primary" icon={<Plus className="h-3.5 w-3.5" />} onClick={openCreate} disabled={forbidden}>
              新建连接
            </Button>
          </div>
        }
      />

      <div className="px-5">
        {forbidden ? (
          <div className="omni-panel omni-dots">
            <EmptyState
              icon={<ShieldAlert className="h-4 w-4" />}
              title="当前账号没有查看连接的权限"
              description="连接管理、查询与终端都属于管理员功能。如需访问，请联系管理员调整你的角色。"
            />
          </div>
        ) : connections.length === 0 ? (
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
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              <StatTile
                large
                label="连接总数"
                value={stats.total}
                hint={
                  Object.keys(health).length > 0
                    ? `在线 ${connections.filter((c) => health[c.id] === true).length} / 离线 ${
                        connections.filter((c) => health[c.id] === false).length
                      }`
                    : `覆盖 ${stats.domains} 个能力域`
                }
              />
              <StatTile large label="数据库" value={stats.dbs} hint="MySQL / PostgreSQL / 达梦 / ClickHouse" />
              <StatTile large label="缓存与消息" value={stats.mid} hint="Redis / Mongo / ES / 时序 / MQ / ZK" />
              <StatTile large label="远程登录" value={stats.remote} hint="SSH / SFTP" />
            </div>

            {view === "tile" ? (
              <div className="mt-5 grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(240px,1fr))]">
                {ordered.map(card)}
              </div>
            ) : (
              <div className="mt-5 space-y-6">
                {groups.map((g) => (
                  <section key={g.key}>
                    <div className="mb-2.5 flex items-center gap-2">
                      <span className="text-[11px] font-medium uppercase tracking-[0.08em] text-content-muted">
                        {g.label}
                      </span>
                      <span className="font-mono text-[10px] text-content-faint">
                        {g.items.length}
                      </span>
                      <span className="h-px flex-1 bg-line-subtle" />
                    </div>
                    <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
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
