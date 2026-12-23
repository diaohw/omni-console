import { useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import { App, Button, Input, InputNumber, Modal, Radio, Tag } from "antd";
import { Database, Plus, RefreshCw, Search, Server } from "lucide-react";
import ConnBar from "../../components/ui/ConnBar";
import ConnOffline from "../../components/ui/ConnOffline";
import DomainLayout from "../../components/domain/DomainLayout";
import { errText, toastError } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import { useConnectionStore } from "../../stores/connectionStore";
import {
  influxBuckets,
  influxCreateBucket,
  influxHealth,
  influxOverview,
} from "../../api/influxdb";
import type { InfluxBucketStat, InfluxHealth, InfluxOverview } from "../../api/influxdb";
import InfluxWorkbench from "./InfluxWorkbench";

const BUCKET_NAME_RE = /^[A-Za-z0-9][A-Za-z0-9_-]*$/;

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

/** Influx 保留策略（秒）转友好文案：0 表示永久，否则按天/小时展示。 */
function fmtRetention(seconds: number): string {
  if (!seconds || seconds <= 0) return "永久保留";
  const days = Math.floor(seconds / 86400);
  if (days >= 1) {
    const hours = Math.floor((seconds % 86400) / 3600);
    return hours ? `${days} 天 ${hours} 小时` : `${days} 天`;
  }
  const hours = Math.floor(seconds / 3600);
  if (hours >= 1) {
    const minutes = Math.floor((seconds % 3600) / 60);
    return minutes ? `${hours} 小时 ${minutes} 分钟` : `${hours} 小时`;
  }
  const minutes = Math.floor(seconds / 60);
  return minutes >= 1 ? `${minutes} 分钟` : `${seconds} 秒`;
}

function bucketTypeLabel(type: string): string {
  if (type === "system") return "系统";
  if (type === "user") return "用户";
  return type || "—";
}

function fmtDateTime(value: string): string {
  if (!value) return "—";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

function savedSelection(connId: string): string {
  try {
    return sessionStorage.getItem(`omni.influx.sel.${connId}`) || "";
  } catch {
    return "";
  }
}

/** 概览里的一格指标，沿用 ES 概览卡片的视觉。 */
function Stat({
  label,
  value,
  hint,
  mono,
  danger,
}: {
  label: string;
  value: string;
  hint?: string;
  mono?: boolean;
  danger?: boolean;
}) {
  return (
    <div className="rounded-lg border border-line bg-surface-panel px-3 py-2">
      <div className="text-[10px] tracking-[0.08em] text-content-faint">{label}</div>
      <div
        className={`mt-0.5 truncate text-sm ${mono ? "font-mono" : ""} ${
          danger ? "text-danger" : "text-content"
        }`}
        title={value}
      >
        {value}
      </div>
      {hint && (
        <div className={`text-[10px] ${danger ? "text-danger" : "text-content-faint"}`}>{hint}</div>
      )}
    </div>
  );
}

export default function InfluxDBPage() {
  const { connId } = useParams<{ connId: string }>();
  // 按 connId 重新挂载：切换连接时清空本页的概览、选中 Bucket 与弹窗状态
  return <InfluxDBView key={connId ?? "missing"} connId={connId ?? ""} />;
}

function InfluxDBView({ connId }: { connId: string }) {
  const { message } = App.useApp();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [overview, setOverview] = useState<InfluxOverview | null>(null);
  const [health, setHealth] = useState<InfluxHealth | null>(null);
  const [buckets, setBuckets] = useState<InfluxBucketStat[]>([]);
  const [bucketsReady, setBucketsReady] = useState(false);
  const [bucketsError, setBucketsError] = useState("");
  const [keyword, setKeyword] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [selected, setSelected] = useState(() => (connId ? savedSelection(connId) : ""));
  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);
  // 新建 Bucket 表单
  const [createVisible, setCreateVisible] = useState(false);
  const [newName, setNewName] = useState("");
  const [retentionMode, setRetentionMode] = useState<"forever" | "custom">("forever");
  const [retentionDays, setRetentionDays] = useState<number | null>(30);
  const [newDesc, setNewDesc] = useState("");
  const [creating, setCreating] = useState(false);

  const loadMeta = (announce = false) => {
    if (!connId) return;
    setRefreshing(true);
    const noteOffline = (e: unknown) => {
      if (isOfflineError(e)) setOffline(true);
    };
    Promise.all([
      influxOverview(connId)
        .then(setOverview)
        .catch((e) => {
          noteOffline(e);
          if (!isOfflineError(e)) toastError("加载概览失败", e);
        }),
      influxBuckets(connId)
        .then((list) => {
          setBuckets(Array.isArray(list) ? list : []);
          setBucketsReady(true);
          setBucketsError("");
        })
        .catch((e) => {
          noteOffline(e);
          setBucketsError(errText(e));
          if (!isOfflineError(e)) toastError("加载 Bucket 列表失败", e);
        }),
      influxHealth(connId)
        .then(setHealth)
        .catch((e) => {
          // 健康检查失败不额外打扰：overview 已经带有 status / message
          noteOffline(e);
        }),
    ]).finally(() => {
      setRefreshing(false);
      if (announce) message.success("已刷新");
    });
  };

  const retry = () => {
    setOffline(false);
    loadMeta();
  };

  useEffect(() => {
    setOffline(false);
    loadMeta();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId]);

  // 顶栏点标签 = 回到概览：选中的 Bucket 是页面内 state，接管后不再走路由跳转
  useEffect(() => {
    const onHome = (e: Event) => {
      // 多个连接标签同时挂载，只响应当前连接那一个
      const detail = (e as CustomEvent<{ connId?: string }>).detail;
      if (detail?.connId && detail.connId !== connId) return;
      if (!selected) return;
      e.preventDefault();
      setSelected("");
    };
    window.addEventListener("omni:conn-home", onHome);
    return () => window.removeEventListener("omni:conn-home", onHome);
  }, [selected, connId]);

  // 选中 Bucket 用 sessionStorage 记住：切到别的连接标签再切回来，还停在上次那个 Bucket
  useEffect(() => {
    if (!connId) return;
    try {
      if (selected) sessionStorage.setItem(`omni.influx.sel.${connId}`, selected);
      else sessionStorage.removeItem(`omni.influx.sel.${connId}`);
    } catch {
      // 存储不可用就只留在内存里
    }
  }, [selected, connId]);

  // Bucket 被删除（或换了列表）后，若已选中的 Bucket 不在列表里则清除选择
  useEffect(() => {
    if (!bucketsReady) return;
    if (selected && !buckets.some((b) => b.name === selected)) setSelected("");
  }, [buckets, bucketsReady, selected]);

  /** 首页 Bucket 目录与左侧列表共用：搜索按名称过滤，用户 Bucket 在前、系统 Bucket 在后。 */
  const visibleBuckets = useMemo(() => {
    const k = keyword.trim().toLowerCase();
    const list = k ? buckets.filter((b) => b.name.toLowerCase().includes(k)) : buckets;
    return [...list].sort((a, b) => {
      const aSystem = a.type === "system";
      const bSystem = b.type === "system";
      if (aSystem !== bSystem) return aSystem ? 1 : -1;
      return a.name.localeCompare(b.name);
    });
  }, [buckets, keyword]);

  const selectedInfo = useMemo(
    () => (selected ? buckets.find((b) => b.name === selected) : undefined),
    [buckets, selected]
  );

  /** 概览优先；overview 拿不到时用 Bucket 列表兜底统计。 */
  const counts = useMemo(() => {
    if (overview) {
      return {
        total: overview.bucketCount,
        user: overview.userBuckets,
        system: overview.systemBuckets,
        finite: overview.finiteRetention,
      };
    }
    if (!bucketsReady) return null;
    const system = buckets.filter((b) => b.type === "system").length;
    return {
      total: buckets.length,
      user: buckets.length - system,
      system,
      finite: buckets.filter((b) => b.retentionSeconds > 0).length,
    };
  }, [overview, bucketsReady, buckets]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  if (offline) {
    return (
      <div className="flex h-full flex-col">
        <ConnBar conn={conn} />
        <ConnOffline onRetry={retry} />
      </div>
    );
  }

  const serviceName = overview?.name || health?.name || "";
  const serviceVersion = overview?.version || health?.version || "";
  const commit = overview?.commit || health?.commit || "";
  const statusRaw = (overview?.status || health?.status || "").toLowerCase();
  const statusColor = statusRaw === "pass" ? "green" : statusRaw === "fail" ? "red" : "gold";
  const healthMessage = overview?.message || health?.message || "";
  const trimmedKeyword = keyword.trim();

  const openCreate = () => {
    setNewName("");
    setRetentionMode("forever");
    setRetentionDays(30);
    setNewDesc("");
    setCreateVisible(true);
  };

  const doCreateBucket = () => {
    if (creating) return;
    const name = newName.trim();
    if (!name) {
      message.error("Bucket 名称不能为空");
      return;
    }
    if (!BUCKET_NAME_RE.test(name)) {
      message.error("Bucket 名称只能包含字母、数字、下划线和连字符，且不能以 _ 或 - 开头");
      return;
    }
    let retentionSeconds = 0;
    if (retentionMode === "custom") {
      if (retentionDays === null || !Number.isInteger(retentionDays) || retentionDays < 1) {
        message.error("保留天数必须为大于等于 1 的整数");
        return;
      }
      retentionSeconds = retentionDays * 86400;
    }
    setCreating(true);
    influxCreateBucket(connId, { name, retentionSeconds, description: newDesc.trim() })
      .then(() => {
        message.success(`已创建 Bucket ${name}`);
        setCreateVisible(false);
        setNewName("");
        setNewDesc("");
        setRetentionMode("forever");
        setRetentionDays(30);
        loadMeta();
      })
      .catch((e) => toastError("创建 Bucket 失败", e))
      .finally(() => setCreating(false));
  };

  return (
    <DomainLayout
      conn={conn}
      asideKey="omni.pane.influxdb"
      hideAside={!selected}
      onTitleClick={() => setSelected("")}
      titlePath={selected || undefined}
      extra={statusRaw ? <Tag color={statusColor}>{statusRaw}</Tag> : undefined}
      aside={
        <>
          <div className="px-3 pb-1.5 pt-2">
            <Input
              size="small"
              allowClear
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              placeholder="搜索 Bucket"
              prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
            />
          </div>
          <div className="px-3 pb-2">
            <Button
              size="small"
              block
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={openCreate}
            >
              新建 Bucket
            </Button>
          </div>
          <div className="flex items-center justify-between px-3 py-1 text-xs text-content-muted">
            <span>
              Bucket（{visibleBuckets.length}
              {trimmedKeyword ? `/${buckets.length}` : ""}）
            </span>
            <button
              type="button"
              title="刷新 Bucket 与集群信息"
              onClick={() => loadMeta(true)}
              className="cursor-pointer rounded p-0.5 text-content-faint hover:bg-surface-raised hover:text-content"
            >
              <RefreshCw className={`h-3 w-3 ${refreshing ? "animate-spin" : ""}`} />
            </button>
          </div>
          {!bucketsReady && !bucketsError && (
            <div className="px-3 py-2 text-xs text-content-faint">加载中…</div>
          )}
          {!bucketsReady && bucketsError && (
            <div className="px-3 py-2 text-xs text-danger">加载失败，点击刷新重试</div>
          )}
          {bucketsReady && buckets.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">暂无 Bucket</div>
          )}
          {bucketsReady && buckets.length > 0 && visibleBuckets.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">
              没有匹配「{trimmedKeyword}」的 Bucket
            </div>
          )}
          {visibleBuckets.map((b) => (
            <button
              key={b.id || b.name}
              type="button"
              onClick={() => setSelected(b.name)}
              className={`flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left transition-colors ${
                selected === b.name
                  ? "bg-primary/15 text-primary"
                  : "text-content hover:bg-surface-raised"
              }`}
            >
              <Database className="h-3.5 w-3.5 shrink-0 text-primary-light" />
              <span className="min-w-0 flex-1">
                <span className="block truncate font-mono text-sm">{b.name}</span>
                <span className="block truncate text-[10px] text-content-faint">
                  {bucketTypeLabel(b.type)} · {fmtRetention(b.retentionSeconds)}
                </span>
              </span>
            </button>
          ))}
        </>
      }
    >
      {!selected ? (
        <div className="h-full overflow-auto p-6">
          <div className="mx-auto w-full max-w-6xl">
            <div className="flex items-center gap-2">
              <Server className="h-4 w-4 text-primary-light" />
              <span className="text-sm font-medium text-content">InfluxDB 概览</span>
              {serviceName && (
                <span className="font-mono text-[11px] text-content-faint">{serviceName}</span>
              )}
              <button
                type="button"
                title="刷新集群信息"
                onClick={() => loadMeta(true)}
                className="ml-1 cursor-pointer rounded p-0.5 text-content-faint hover:bg-surface-raised hover:text-content"
              >
                <RefreshCw className={`h-3 w-3 ${refreshing ? "animate-spin" : ""}`} />
              </button>
            </div>

            {healthMessage && (
              <div
                className={`mt-2 flex items-start gap-1.5 text-xs ${
                  statusRaw === "fail" ? "text-danger" : "text-content-muted"
                }`}
              >
                <span
                  className={`mt-1.5 inline-block h-1.5 w-1.5 shrink-0 rounded-full ${
                    statusRaw === "fail" ? "bg-danger" : "bg-emerald-500"
                  }`}
                />
                <span className="break-all">健康消息：{healthMessage}</span>
              </div>
            )}

            <div className="mt-3 grid grid-cols-2 gap-2 lg:grid-cols-4">
              <Stat label="服务名称" value={serviceName || "—"} mono />
              <Stat
                label="版本"
                value={serviceVersion || "—"}
                mono
                hint={commit ? `commit ${commit.slice(0, 10)}` : undefined}
              />
              <Stat label="状态" value={statusRaw || "—"} danger={statusRaw === "fail"} />
              <Stat label="组织" value={overview?.org || "—"} mono />
              <Stat
                label="Bucket 总数"
                value={counts ? counts.total.toLocaleString() : "—"}
              />
              <Stat
                label="用户 Bucket"
                value={counts ? counts.user.toLocaleString() : "—"}
              />
              <Stat
                label="系统 Bucket"
                value={counts ? counts.system.toLocaleString() : "—"}
              />
              <Stat
                label="有限保留策略"
                value={counts ? counts.finite.toLocaleString() : "—"}
                hint="不含永久保留的 Bucket"
              />
            </div>

            <div className="mt-6 flex flex-wrap items-center gap-2">
              <span className="text-sm font-medium text-content">
                Bucket（{visibleBuckets.length}
                {trimmedKeyword ? `/${buckets.length}` : ""}）
              </span>
              <Input
                size="small"
                allowClear
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                placeholder="搜索 Bucket"
                prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
                className="w-56"
              />
              <span className="text-[11px] text-content-faint">
                点击一行进入该 Bucket 的查询工作台
              </span>
              <Button
                size="small"
                icon={<Plus className="h-3.5 w-3.5" />}
                className="ml-auto"
                onClick={openCreate}
              >
                新建 Bucket
              </Button>
            </div>

            {bucketsError && (
              <div className="mt-2 flex items-center gap-2 rounded-lg border border-danger/30 bg-danger/5 px-3 py-2 text-xs text-danger">
                <span className="min-w-0 break-all">Bucket 列表加载失败：{bucketsError}</span>
                <button
                  type="button"
                  className="ml-auto shrink-0 cursor-pointer underline"
                  onClick={() => loadMeta()}
                >
                  重试
                </button>
              </div>
            )}

            <div className="mt-2 overflow-x-auto rounded-lg border border-line">
              <table className="w-full min-w-[760px] text-xs">
                <thead>
                  <tr className="bg-surface-raised/50 text-content-faint">
                    <th className="px-3 py-1.5 text-left font-normal">名称</th>
                    <th className="px-3 py-1.5 text-left font-normal">类型</th>
                    <th className="px-3 py-1.5 text-left font-normal">保留策略</th>
                    <th className="px-3 py-1.5 text-left font-normal">创建时间</th>
                    <th className="px-3 py-1.5 text-left font-normal">描述</th>
                  </tr>
                </thead>
                <tbody>
                  {visibleBuckets.map((b) => (
                    <tr
                      key={b.id || b.name}
                      onClick={() => setSelected(b.name)}
                      className="cursor-pointer border-t border-line-subtle text-content hover:bg-surface-raised"
                    >
                      <td className="px-3 py-1.5">
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            setSelected(b.name);
                          }}
                          className="inline-flex cursor-pointer items-center gap-1.5 font-mono text-content hover:text-primary hover:underline"
                        >
                          <Database className="h-3.5 w-3.5 shrink-0 text-primary-light" />
                          {b.name}
                        </button>
                      </td>
                      <td className="px-3 py-1.5">
                        <Tag
                          color={b.type === "system" ? "gold" : "blue"}
                          className="!m-0"
                        >
                          {bucketTypeLabel(b.type)}
                        </Tag>
                      </td>
                      <td className="whitespace-nowrap px-3 py-1.5 tabular-nums text-content-muted">
                        {fmtRetention(b.retentionSeconds)}
                      </td>
                      <td className="whitespace-nowrap px-3 py-1.5 text-content-muted">
                        {fmtDateTime(b.createdAt)}
                      </td>
                      <td
                        className="max-w-[320px] truncate px-3 py-1.5 text-content-muted"
                        title={b.description || undefined}
                      >
                        {b.description || "—"}
                      </td>
                    </tr>
                  ))}
                  {visibleBuckets.length === 0 && (
                    <tr>
                      <td colSpan={5} className="px-3 py-6 text-center text-content-faint">
                        {trimmedKeyword
                          ? `没有匹配「${trimmedKeyword}」的 Bucket`
                          : bucketsReady
                            ? "暂无 Bucket，点击右上角“新建 Bucket”创建第一个"
                            : refreshing
                              ? "读取 Bucket 中…"
                              : "暂无 Bucket"}
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      ) : (
        <InfluxWorkbench
          key={selected}
          connId={connId}
          bucket={selected}
          bucketInfo={selectedInfo}
          onChanged={() => loadMeta()}
        />
      )}

      <Modal
        open={createVisible}
        title="新建 Bucket"
        onCancel={() => {
          if (!creating) setCreateVisible(false);
        }}
        footer={
          <div className="flex justify-end gap-2">
            <Button disabled={creating} onClick={() => setCreateVisible(false)}>
              取消
            </Button>
            <Button type="primary" loading={creating} onClick={doCreateBucket}>
              创建
            </Button>
          </div>
        }
        width={480}
      >
        <div className="space-y-3 pt-1">
          <div>
            <div className="mb-1 text-xs text-content-muted">Bucket 名称</div>
            <Input
              autoFocus
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="如 device-metrics"
              onPressEnter={doCreateBucket}
            />
            {newName.trim() && !BUCKET_NAME_RE.test(newName.trim()) ? (
              <div className="mt-1 text-[11px] text-danger">
                名称只能包含字母、数字、下划线和连字符，且必须以字母或数字开头
              </div>
            ) : (
              <div className="mt-1 text-[11px] text-content-faint">
                仅支持字母、数字、下划线和连字符，且不能以 _ 或 - 开头
              </div>
            )}
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">保留策略</div>
            <Radio.Group
              value={retentionMode}
              onChange={(e) => setRetentionMode(e.target.value as "forever" | "custom")}
            >
              <Radio value="forever">永久保留</Radio>
              <Radio value="custom">自定义天数</Radio>
            </Radio.Group>
            {retentionMode === "custom" && (
              <div className="mt-2">
                <InputNumber
                  min={1}
                  precision={0}
                  value={retentionDays}
                  onChange={(v) => setRetentionDays(typeof v === "number" ? v : null)}
                  addonAfter="天"
                  className="w-40"
                  placeholder="保留天数"
                />
              </div>
            )}
            <div className="mt-1 text-[11px] text-content-faint">
              永久保留对应 retentionSeconds = 0；自定义天数按 1 天 = 86400 秒换算。
            </div>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">描述（可选）</div>
            <Input.TextArea
              value={newDesc}
              onChange={(e) => setNewDesc(e.target.value)}
              rows={2}
              placeholder="用于说明该 Bucket 的用途"
              maxLength={200}
              showCount
            />
          </div>
        </div>
      </Modal>
    </DomainLayout>
  );
}
