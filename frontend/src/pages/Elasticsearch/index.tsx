import { toastError } from "../../lib/toast";
import { useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import Editor from "@monaco-editor/react";
import { ArrowLeft, Database, RefreshCw, Search, Server } from "lucide-react";
import { App, Button, Input, Modal, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import DomainLayout from "../../components/domain/DomainLayout";
import JsonDocWorkbench from "../../components/domain/JsonDocWorkbench";
import {
  esHealth,
  esIndices,
  esIndexStats,
  esOverview,
  esSearch,
  esIndexDoc,
  esDeleteDoc,
} from "../../api/es";
import type { EsClusterSummary, EsIndexStat } from "../../api/es";

const DEFAULT_DSL = `{\n  "query": {\n    "match_all": {}\n  },\n  "size": 20\n}`;

/** 字节数转可读体量：索引大小差几个数量级，固定单位没法看。 */
function fmtBytes(n: number): string {
  if (!n) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i += 1;
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

/** 集群概览里的一格指标。 */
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

export default function ElasticsearchPage() {
  const { message } = App.useApp();
  const editorDark = useThemeStore((s) => s.dark);
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [stats, setStats] = useState<EsIndexStat[]>([]);
  const [summary, setSummary] = useState<EsClusterSummary | null>(null);
  const [keyword, setKeyword] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [selected, setSelected] = useState("");
  const [health, setHealth] = useState<Record<string, unknown> | null>(null);
  const [dsl, setDsl] = useState(DEFAULT_DSL);
  const [result, setResult] = useState<Record<string, unknown> | null>(null);
  const [loading, setLoading] = useState(false);
  const [searched, setSearched] = useState(false);
  const [insertVisible, setInsertVisible] = useState(false);
  const [insertDoc, setInsertDoc] = useState("{}");

  const loadMeta = (announce = false) => {
    if (!connId) return;
    setRefreshing(true);
    Promise.all([
      esIndexStats(connId)
        .then(setStats)
        .catch((e) => {
          // 老版本引擎没有 index-stats，退回只要索引名
          toastError("加载索引体量失败", e);
          return esIndices(connId).then((list) =>
            setStats(list.map((n) => ({ name: n, pri: 0, rep: 0, docsCount: 0, storeSize: 0 })))
          );
        }),
      esOverview(connId)
        .then(setSummary)
        .catch((e) => toastError("加载集群详情失败", e)),
      esHealth(connId)
        .then(setHealth)
        .catch((e) => toastError("加载健康信息失败", e)),
    ]).finally(() => {
      setRefreshing(false);
      if (announce) message.success("已刷新");
    });
  };

  useEffect(() => {
    loadMeta();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId]);

  // 索引名以体量列表为准（index-stats 拿不到时会退回 esIndices 的名字列表）
  const names = useMemo(() => stats.map((s) => s.name), [stats]);

  /** 首页索引目录与左侧列表共用：按占用从大到小排，大索引优先被看见。 */
  const filteredStats = useMemo(() => {
    const k = keyword.trim().toLowerCase();
    return stats
      .filter((s) => !k || s.name.toLowerCase().includes(k))
      .sort((a, b) => b.storeSize - a.storeSize);
  }, [stats, keyword]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const biggest = stats.reduce<EsIndexStat | null>(
    (max, s) => (!max || s.storeSize > max.storeSize ? s : max),
    null
  );
  const status = summary?.status ?? (health?.status as string | undefined);

  const runSearch = () => {
    if (!selected) return;
    setLoading(true);
    esSearch(connId, selected, dsl)
      .then((r) => {
        setResult(r);
        setSearched(true);
      })
      .catch((e) => toastError("查询失败", e))
      .finally(() => setLoading(false));
  };

  const doInsert = () => {
    if (!selected) return;
    esIndexDoc(connId, selected, insertDoc)
      .then(() => {
        message.success("已索引文档");
        setInsertVisible(false);
        setInsertDoc("{}");
        runSearch();
        loadMeta();
      })
      .catch((e) => {
        toastError("索引失败", e);
      });
  };

  const removeDoc = (doc: unknown) => {
    const id = (doc as { _id?: string })._id;
    if (!id) return;
    return esDeleteDoc(connId, selected, id)
      .then(() => {
        message.success("已删除");
        runSearch();
      })
      .catch((e) => {
        toastError("删除失败", e);
      });
  };

  const hits = (result?.hits as { hits?: unknown[]; total?: unknown })?.hits ?? [];
  const total = (result?.hits as { total?: { value?: number } | number })?.total;
  const totalValue = typeof total === "number" ? total : total?.value;

  /** 选中索引后立刻按当前 DSL 拉一页数据，不用再点一次「查询」。 */
  const selectIndex = (idx: string) => {
    if (!connId) return;
    setSelected(idx);
    setResult(null);
    setSearched(false);
    setLoading(true);
    esSearch(connId, idx, dsl)
      .then((r) => {
        setResult(r);
        setSearched(true);
      })
      .catch((e) => toastError("查询失败", e))
      .finally(() => setLoading(false));
  };

  return (
    <DomainLayout
      conn={conn}
      asideKey="omni.pane.es"
      hideAside={!selected}
      extra={
        status && (
          <Tag color={status === "green" ? "green" : status === "yellow" ? "gold" : "red"}>
            {status}
          </Tag>
        )
      }
      aside={
        <>
          <button
            type="button"
            title="返回该连接首页（集群概览 + 索引目录）"
            onClick={() => setSelected("")}
            className="flex w-full cursor-pointer items-center gap-1.5 border-b border-line-subtle px-3 py-1.5 text-xs text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            集群概览
          </button>
          <div className="px-3 pb-1.5 pt-2">
            <Input
              size="small"
              allowClear
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              placeholder="搜索索引"
              prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
            />
          </div>
          <div className="flex items-center justify-end gap-1 px-3 py-1 text-xs text-content-muted">
            <span>
              索引（{filteredStats.length}
              {keyword.trim() ? `/${names.length}` : ""}）
            </span>
            <button
              type="button"
              title="刷新索引与集群信息"
              onClick={() => loadMeta(true)}
              className="cursor-pointer rounded p-0.5 text-content-faint hover:bg-surface-raised hover:text-content"
            >
              <RefreshCw className={`h-3 w-3 ${refreshing ? "animate-spin" : ""}`} />
            </button>
          </div>
          {names.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">加载中…</div>
          )}
          {names.length > 0 && filteredStats.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">没有匹配「{keyword.trim()}」的索引</div>
          )}
          {filteredStats.map((s) => (
            <button
              key={s.name}
              type="button"
              onClick={() => selectIndex(s.name)}
              className={`flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left transition-colors ${
                selected === s.name
                  ? "bg-primary/15 text-primary"
                  : "text-content hover:bg-surface-raised"
              }`}
            >
              <Database className="h-3.5 w-3.5 shrink-0 text-primary-light" />
              <span className="min-w-0 flex-1">
                <span className="block truncate font-mono text-sm">{s.name}</span>
                <span className="block text-[10px] text-content-faint">
                  {s.docsCount.toLocaleString()} 文档 · {s.pri}P{s.rep}R
                </span>
              </span>
              <span
                className="shrink-0 font-mono text-[11px] text-content-muted"
                title={`${s.storeSize.toLocaleString()} 字节`}
              >
                {fmtBytes(s.storeSize)}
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
              <span className="text-sm font-medium text-content">集群概览</span>
              {summary?.nodeName && (
                <span className="font-mono text-[11px] text-content-faint">{summary.nodeName}</span>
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

            <div className="mt-3 grid grid-cols-2 gap-2 lg:grid-cols-4">
              <Stat label="集群名称" value={summary?.clusterName || "—"} mono />
              <Stat label="版本" value={summary?.version || "—"} mono />
              <Stat
                label="节点"
                value={summary ? String(summary.nodes) : "—"}
                hint={summary ? `数据节点 ${summary.dataNodes}` : undefined}
              />
              <Stat
                label="分片"
                value={summary ? `${summary.activeShards} 活动` : "—"}
                hint={
                  summary
                    ? summary.unassigned > 0
                      ? `${summary.unassigned} 未分配`
                      : "全部已分配"
                    : undefined
                }
                danger={Boolean(summary && summary.unassigned > 0)}
              />
              <Stat label="索引" value={String(summary?.indexCount ?? names.length)} />
              <Stat label="文档总数" value={(summary?.docsCount ?? 0).toLocaleString()} />
              <Stat label="磁盘占用" value={fmtBytes(summary?.storeSize ?? 0)} mono />
              <Stat
                label="最大索引"
                value={biggest?.name ?? "—"}
                hint={biggest ? fmtBytes(biggest.storeSize) : undefined}
              />
            </div>

            <div className="mt-6 flex flex-wrap items-center gap-2">
              <span className="text-sm font-medium text-content">
                索引（{filteredStats.length}
                {keyword.trim() ? `/${names.length}` : ""}）
              </span>
              <Input
                size="small"
                allowClear
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                placeholder="搜索索引"
                prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
                className="w-56"
              />
              <span className="text-[11px] text-content-faint">点击一行进入该索引的查询工作台</span>
            </div>

            <div className="mt-2 overflow-hidden rounded-lg border border-line">
              <table className="w-full text-xs">
                <thead>
                  <tr className="bg-surface-raised/50 text-content-faint">
                    <th className="px-3 py-1.5 text-left font-normal">索引</th>
                    <th className="px-3 py-1.5 text-left font-normal">健康</th>
                    <th className="px-3 py-1.5 text-right font-normal">分片</th>
                    <th className="px-3 py-1.5 text-right font-normal">文档</th>
                    <th className="px-3 py-1.5 text-right font-normal">占用</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredStats.map((s) => (
                    <tr
                      key={s.name}
                      onClick={() => selectIndex(s.name)}
                      className="cursor-pointer border-t border-line-subtle text-content hover:bg-surface-raised"
                    >
                      <td className="px-3 py-1.5">
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            selectIndex(s.name);
                          }}
                          className="cursor-pointer font-mono text-content hover:text-primary hover:underline"
                        >
                          {s.name}
                        </button>
                      </td>
                      <td className="px-3 py-1.5">
                        <span className="inline-flex items-center gap-1.5">
                          <span
                            className={`inline-block h-1.5 w-1.5 rounded-full ${
                              s.health === "green"
                                ? "bg-emerald-500"
                                : s.health === "yellow"
                                  ? "bg-amber-400"
                                  : s.health
                                    ? "bg-danger"
                                    : "bg-content-faint"
                            }`}
                          />
                          <span className="text-[11px] text-content-muted">{s.health || "—"}</span>
                        </span>
                      </td>
                      <td className="px-3 py-1.5 text-right tabular-nums text-content-muted">
                        {s.pri}P{s.rep}R
                      </td>
                      <td className="px-3 py-1.5 text-right tabular-nums text-content-muted">
                        {s.docsCount.toLocaleString()}
                      </td>
                      <td className="px-3 py-1.5 text-right font-mono">{fmtBytes(s.storeSize)}</td>
                    </tr>
                  ))}
                  {filteredStats.length === 0 && (
                    <tr>
                      <td colSpan={5} className="px-3 py-3 text-center text-content-faint">
                        {names.length
                          ? `没有匹配「${keyword.trim()}」的索引`
                          : refreshing
                            ? "读取索引中…"
                            : "暂无索引"}
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      ) : (
        <JsonDocWorkbench
        nodeLabel={selected || "选择索引"}
        ready={Boolean(selected)}
        notReadyHint="先在左侧选择索引"
        editorValue={dsl}
        onEditorChange={setDsl}
        onRun={runSearch}
        running={loading}
        insertLabel="索引文档"
        onInsert={() => setInsertVisible(true)}
        docs={hits}
        searched={searched}
        emptyHint="写好 DSL 后点击查询"
        onDelete={removeDoc}
        editorHeight={220}
        footer={
          searched &&
          result && (
            <span>
              命中 {totalValue ?? hits.length} 条，本次返回 {hits.length} 条（条数由 DSL 的 size
              决定）
            </span>
          )
        }
        />
      )}

      <Modal
        open={insertVisible}
        title="索引文档"
        onCancel={() => setInsertVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setInsertVisible(false)}>取消</Button>
            <Button type="primary" onClick={doInsert}>
              索引
            </Button>
          </div>
        }
        width={720}
      >
        <Editor
          height="300px"
          language="json"
          theme={editorDark ? "vs-dark" : "vs"}
          value={insertDoc}
          onChange={(v) => setInsertDoc(v ?? "{}")}
          options={{ minimap: { enabled: false }, fontSize: 13 }}
        />
      </Modal>
    </DomainLayout>
  );
}
