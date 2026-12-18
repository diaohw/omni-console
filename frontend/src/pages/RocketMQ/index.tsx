import { toastError } from "../../lib/toast";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import { Plus, RefreshCw, Send, Trash2, X } from "lucide-react";
import {
  App,
  AutoComplete,
  Button,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Table,
  Tabs,
} from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import Pager from "../../components/domain/Pager";
import {
  rmqTopics,
  rmqGroups,
  rmqQueues,
  rmqPublish,
  rmqCreateTopic,
  rmqDeleteTopic,
  rmqGroupStats,
  rmqResetOffset,
  rmqGroupMembers,
  rmqQueryMessages,
  rmqDLQMessages,
  rmqMessageTrace,
  type RmqQueueStat,
  type RmqMember,
  type RmqQueryMessage,
  type RmqTraceStage,
} from "../../api/rocketmq";

type Row = Record<string, unknown>;

// 值看起来像 JSON 就格式化，否则原样返回——纯文本消息不被动。
function pretty(v: string): string {
  const t = v.trim();
  if ((t.startsWith("{") && t.endsWith("}")) || (t.startsWith("[") && t.endsWith("]"))) {
    try {
      return JSON.stringify(JSON.parse(t), null, 2);
    } catch {
      return v;
    }
  }
  return v;
}

function fmtTime(iso: string): string {
  if (!iso) return "—";
  const ms = new Date(iso).getTime();
  if (Number.isNaN(ms)) return iso;
  return new Date(ms).toLocaleString("zh-CN", { hour12: false });
}

// 十六进制视图：按字节分组，方便排查二进制/压缩载荷
function hexDump(v: string): string {
  const bytes = new TextEncoder().encode(v);
  if (bytes.length === 0) return "(空)";
  const lines: string[] = [];
  for (let i = 0; i < bytes.length; i += 16) {
    const chunk = bytes.slice(i, i + 16);
    const hex = Array.from(chunk)
      .map((b) => b.toString(16).padStart(2, "0"))
      .join(" ")
      .padEnd(47, " ");
    const ascii = Array.from(chunk)
      .map((b) => (b >= 32 && b < 127 ? String.fromCharCode(b) : "."))
      .join("");
    lines.push(`${i.toString(16).padStart(8, "0")}  ${hex}  |${ascii}|`);
  }
  return lines.join("\n");
}

export default function RocketMQPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [active, setActive] = useState("topics");
  const [topics, setTopics] = useState<Row[]>([]);
  const [groups, setGroups] = useState<Row[]>([]);
  const [queues, setQueues] = useState<Row[]>([]);
  const [queueTopic, setQueueTopic] = useState("");

  const [statsTopic, setStatsTopic] = useState("");
  const [statsGroup, setStatsGroup] = useState("");
  const [stats, setStats] = useState<RmqQueueStat[]>([]);
  const [members, setMembers] = useState<RmqMember[]>([]);
  const [resetOpen, setResetOpen] = useState(false);
  const [resetStat, setResetStat] = useState<RmqQueueStat | null>(null);
  const [resetOffsetVal, setResetOffsetVal] = useState(0);

  const [group, setGroup] = useState("");
  const [browseTopic, setBrowseTopic] = useState("");
  const [msgOrder, setMsgOrder] = useState<"asc" | "desc">("asc");
  const [msgHex, setMsgHex] = useState(false);

  // 只读消息查询（Remoting 路径）
  const [queryRows, setQueryRows] = useState<RmqQueryMessage[]>([]);
  const [queryLoading, setQueryLoading] = useState(false);
  // 本批客户端分页：后端批量拉取后，前端按页切片展示
  const [queryPage, setQueryPage] = useState(1);
  const [queryPageSize, setQueryPageSize] = useState(10);
  const [qMsgId, setQMsgId] = useState("");
  const [qKey, setQKey] = useState("");
  const [qTag, setQTag] = useState("");
  const [qStart, setQStart] = useState("");
  const [qEnd, setQEnd] = useState("");
  const [qLimit, setQLimit] = useState(50);
  const [detailMsg, setDetailMsg] = useState<RmqQueryMessage | null>(null);
  const [traceStages, setTraceStages] = useState<RmqTraceStage[]>([]);
  const [traceLoading, setTraceLoading] = useState(false);
  const [dlqOpen, setDlqOpen] = useState(false);
  const [dlqRows, setDlqRows] = useState<RmqQueryMessage[]>([]);
  const [dlqGroup, setDlqGroup] = useState("");
  const [dlqLoading, setDlqLoading] = useState(false);

  const [pubTopic, setPubTopic] = useState("");
  const [pubTag, setPubTag] = useState("");
  const [pubPayload, setPubPayload] = useState("");
  const [pubCount, setPubCount] = useState(1);

  const [createOpen, setCreateOpen] = useState(false);
  const [newTopic, setNewTopic] = useState("");
  const [newRead, setNewRead] = useState(4);
  const [newWrite, setNewWrite] = useState(4);

  const reloadTopics = useCallback(() => {
    if (!connId) return;
    rmqTopics(connId).then(setTopics).catch((e) => toastError(e));
  }, [connId]);

  useEffect(() => {
    if (!connId) return;
    reloadTopics();
    rmqGroups(connId).then(setGroups).catch((e) => toastError(e));
  }, [connId, reloadTopics]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const copyText = (txt: string, label: string) => {
    if (txt == null || txt === "") {
      message.warning(`该消息没有${label}`);
      return;
    }
    navigator.clipboard
      ?.writeText(txt)
      .then(() => message.success(`已复制${label}`))
      .catch(() => message.warning("复制失败"));
  };

  const toMs = (v: string): number | undefined => {
    if (!v) return undefined;
    const t = new Date(v).getTime();
    return Number.isNaN(t) ? undefined : t;
  };

  const runQuery = () => {
    if (!browseTopic.trim() && !qMsgId.trim()) {
      message.warning("请选择主题或填写 MessageId");
      return;
    }
    setQueryLoading(true);
    setDetailMsg(null);
    setTraceStages([]);
    setQueryPage(1);
    rmqQueryMessages(connId, {
      group: group.trim(),
      topic: browseTopic.trim(),
      key: qKey.trim(),
      msgId: qMsgId.trim(),
      tag: qTag.trim(),
      beginMs: toMs(qStart),
      endMs: toMs(qEnd),
      limit: qLimit,
      order: msgOrder,
    })
      .then(setQueryRows)
      .catch((e) => toastError("查询消息失败", e))
      .finally(() => setQueryLoading(false));
  };

  const loadTrace = (m: RmqQueryMessage) => {
    setTraceLoading(true);
    setTraceStages([]);
    rmqMessageTrace(connId, group.trim(), m.topic, m.messageId)
      .then(setTraceStages)
      .catch(() => setTraceStages([]))
      .finally(() => setTraceLoading(false));
  };

  const openDetail = (m: RmqQueryMessage) => {
    setDetailMsg(m);
    loadTrace(m);
  };

  const openDLQ = (g: string) => {
    setDlqGroup(g);
    setDlqOpen(true);
    setDlqLoading(true);
    setDlqRows([]);
    rmqDLQMessages(connId, g, 50)
      .then(setDlqRows)
      .catch((e) => toastError("加载死信失败", e))
      .finally(() => setDlqLoading(false));
  };

  // 后端已按时间/位点排序，这里只对本批拉取结果做分页切片。
  const queryPageCount = Math.max(1, Math.ceil(queryRows.length / queryPageSize));
  const safeQueryPage = Math.min(queryPage, queryPageCount);
  const queryPageRows = useMemo(
    () => queryRows.slice((safeQueryPage - 1) * queryPageSize, safeQueryPage * queryPageSize),
    [queryRows, safeQueryPage, queryPageSize]
  );

  const switchMsgOrder = (o: "asc" | "desc") => {
    setMsgOrder(o);
    setQueryPage(1);
  };

  const publish = () => {
    if (!pubTopic.trim() || !pubPayload.trim()) {
      message.warning("请输入主题与消息内容");
      return;
    }
    rmqPublish(connId, pubTopic.trim(), pubTag.trim(), pubPayload, pubCount)
      .then((r) => {
        message.success(`已发布 ${r.sent} 条`);
        setPubPayload("");
      })
      .catch((e) => toastError("发布失败", e));
  };

  const openCreate = () => {
    setNewTopic("");
    setNewRead(4);
    setNewWrite(4);
    setCreateOpen(true);
  };

  const submitCreate = () => {
    if (!newTopic.trim()) {
      message.warning("请输入主题名");
      return;
    }
    rmqCreateTopic(connId, newTopic.trim(), newRead, newWrite)
      .then(() => {
        message.success("主题已创建");
        setCreateOpen(false);
        reloadTopics();
      })
      .catch((e) => toastError("创建主题失败", e));
  };

  const removeTopic = (name: string) => {
    rmqDeleteTopic(connId, name)
      .then(() => {
        message.success("主题已删除");
        reloadTopics();
      })
      .catch((e) => toastError("删除主题失败", e));
  };

  const pickQueueTopic = (topic: string) => {
    setQueueTopic(topic);
    if (!topic) {
      setQueues([]);
      return;
    }
    rmqQueues(connId, topic)
      .then(setQueues)
      .catch((e) => toastError("获取队列失败", e));
  };

  const loadStats = (group: string, topic: string) => {
    if (!topic.trim()) {
      message.warning("请先选择主题");
      return;
    }
    rmqGroupStats(connId, group, topic.trim())
      .then((list) => {
        setStatsGroup(group);
        setStats(list);
      })
      .catch((e) => toastError("获取堆积信息失败", e));
    rmqGroupMembers(connId, group)
      .then(setMembers)
      .catch((e) => toastError("获取成员失败", e));
  };

  const pickStatsTopic = (topic: string) => {
    setStatsTopic(topic);
    if (statsGroup) {
      loadStats(statsGroup, topic);
    }
  };

  const openReset = (stat: RmqQueueStat) => {
    setResetStat(stat);
    setResetOffsetVal(stat.consumed >= 0 ? stat.consumed : 0);
    setResetOpen(true);
  };

  const submitReset = () => {
    if (!resetStat || !statsGroup || !statsTopic) return;
    rmqResetOffset(connId, statsGroup, statsTopic, resetStat.queueId, resetOffsetVal)
      .then(() => {
        message.success("位点已重置");
        setResetOpen(false);
        loadStats(statsGroup, statsTopic);
      })
      .catch((e) => toastError("重置位点失败", e));
  };

  const topicOptions = topics.map((t) => String(t.name ?? ""));

  useEffect(() => {
    if (!statsTopic && topicOptions.length > 0) {
      setStatsTopic(topicOptions[0]);
    }
  }, [topicOptions, statsTopic]);

  const nameColumns = [{ title: "名称", dataIndex: "name", key: "name" }];

  const pickTopic = (name: string) => {
    setBrowseTopic(name);
    setActive("messages");
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar conn={conn} />
      <div className="flex min-h-0 flex-1 flex-col p-4">
        <Tabs
          activeKey={active}
          onChange={setActive}
          className="omni-tabs-pills omni-tabs-fill"
          items={[
            {
              key: "topics",
              label: `主题（${topics.length}）`,
              children: (
                <div className="space-y-3">
                  <div className="flex items-center gap-2">
                    <Button type="primary" icon={<Plus className="h-4 w-4" />} onClick={openCreate}>
                      新建主题
                    </Button>
                    <Button icon={<RefreshCw className="h-4 w-4" />} onClick={reloadTopics}>
                      刷新
                    </Button>
                  </div>
                  <Table
                    rowKey="name"
                    size="small"
                    pagination={false}
                    dataSource={topics}
                    columns={[
                      ...nameColumns,
                      {
                        title: "操作",
                        key: "op",
                        width: 120,
                        render: (_: unknown, r: Row) => (
                          <Popconfirm
                            title={`删除主题 ${r.name}？`}
                            onConfirm={() => removeTopic(String(r.name ?? ""))}
                            okText="删除"
                            cancelText="取消"
                          >
                            <Button size="small" danger icon={<Trash2 className="h-3.5 w-3.5" />}>
                              删除
                            </Button>
                          </Popconfirm>
                        ),
                      },
                    ]}
                    onRow={(r) => ({
                      onClick: () => pickTopic(String(r.name ?? "")),
                      style: { cursor: "pointer" },
                    })}
                    locale={{ emptyText: "暂无主题" }}
                  />
                </div>
              ),
            },
            {
              key: "queues",
              label: "队列",
              children: (
                <div className="space-y-3">
                  <Select
                    showSearch
                    allowClear
                    style={{ width: 320 }}
                    placeholder="选择主题查看队列"
                    value={queueTopic || undefined}
                    options={topicOptions.map((t) => ({ label: t, value: t }))}
                    onChange={pickQueueTopic}
                  />
                  <Table
                    rowKey={(_, i) => String(i)}
                    size="small"
                    pagination={false}
                    dataSource={queues}
                    columns={[
                      { title: "Broker", dataIndex: "brokerName", key: "brokerName" },
                      { title: "队列 ID", dataIndex: "queueId", key: "queueId" },
                    ]}
                    locale={{ emptyText: "选择主题后展示队列" }}
                  />
                </div>
              ),
            },
            {
              key: "groups",
              label: `消费组（${groups.length}）`,
              children: (
                <div className="space-y-3">
                  <Select
                    showSearch
                    allowClear
                    style={{ width: 320 }}
                    placeholder="选择主题查看堆积"
                    value={statsTopic || undefined}
                    options={topicOptions.map((t) => ({ label: t, value: t }))}
                    onChange={pickStatsTopic}
                  />
                  <Table
                    rowKey="name"
                    size="small"
                    pagination={false}
                    dataSource={groups}
                    columns={[
                      ...nameColumns,
                      {
                        title: "操作",
                        key: "op",
                        width: 180,
                        render: (_: unknown, r: Row) => {
                          const name = String(r.name ?? "");
                          return (
                            <span className="inline-flex gap-1">
                              <Button size="small" onClick={() => loadStats(name, statsTopic)}>
                                查看堆积
                              </Button>
                              <Button size="small" onClick={() => openDLQ(name)}>
                                死信
                              </Button>
                            </span>
                          );
                        },
                      },
                    ]}
                    locale={{ emptyText: "暂无消费组" }}
                  />
                  {statsGroup && (
                    <>
                      <div className="pt-2 text-sm text-content-muted">
                        消费组：{statsGroup}
                      </div>
                      <div className="text-xs text-content-muted">在线成员（{members.length}）</div>
                      <Table
                        rowKey={(_, i) => `${statsGroup}-m-${i}`}
                        size="small"
                        pagination={false}
                        dataSource={members}
                        columns={[
                          { title: "客户端 ID", dataIndex: "clientId", key: "clientId" },
                          { title: "地址", dataIndex: "clientAddr", key: "clientAddr" },
                          { title: "语言", dataIndex: "language", key: "language" },
                          { title: "版本", dataIndex: "version", key: "version" },
                        ]}
                        locale={{ emptyText: "暂无在线消费者" }}
                      />
                      <div className="text-xs text-content-muted pt-2">队列堆积</div>
                      <Table
                        rowKey={(_, i) => `${statsGroup}-${i}`}
                        size="small"
                        pagination={false}
                        dataSource={stats}
                        columns={[
                          { title: "Broker", dataIndex: "brokerName", key: "brokerName" },
                          { title: "队列 ID", dataIndex: "queueId", key: "queueId" },
                          {
                            title: "已消费位点",
                            dataIndex: "consumed",
                            key: "consumed",
                            render: (v: number) => (v < 0 ? "-" : v),
                          },
                          { title: "最新位点", dataIndex: "brokerEnd", key: "brokerEnd" },
                          {
                            title: "堆积 Lag",
                            dataIndex: "lag",
                            key: "lag",
                            render: (v: number) => (
                              <span className={v > 0 ? "text-danger" : ""}>{v}</span>
                            ),
                          },
                          {
                            title: "操作",
                            key: "op",
                            width: 120,
                            render: (_: unknown, s: RmqQueueStat) => (
                              <Button size="small" onClick={() => openReset(s)}>
                                重置位点
                              </Button>
                            ),
                          },
                        ]}
                        locale={{ emptyText: "暂无队列数据" }}
                      />
                    </>
                  )}
                </div>
              ),
            },
            {
              key: "messages",
              label: "消息浏览",
              children: (
                <div className="flex min-h-0 flex-1 flex-col gap-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <Input
                      value={group}
                      onChange={(e) => setGroup(e.target.value)}
                      placeholder="消费组（可选，用于轨迹/堆积）"
                      style={{ width: 220 }}
                    />
                    <Select
                      showSearch
                      allowClear
                      style={{ width: 220 }}
                      placeholder="选择主题"
                      value={browseTopic || undefined}
                      options={topicOptions.map((t) => ({ label: t, value: t }))}
                      onChange={(v) => setBrowseTopic(v ?? "")}
                    />
                    <Input
                      value={qMsgId}
                      onChange={(e) => setQMsgId(e.target.value)}
                      placeholder="MessageId（精确查询）"
                      allowClear
                      style={{ width: 220 }}
                    />
                    <Input
                      value={qKey}
                      onChange={(e) => setQKey(e.target.value)}
                      placeholder="Key 过滤"
                      allowClear
                      style={{ width: 140 }}
                    />
                    <Input
                      value={qTag}
                      onChange={(e) => setQTag(e.target.value)}
                      placeholder="Tag 过滤"
                      allowClear
                      style={{ width: 120 }}
                    />
                    <input
                      type="datetime-local"
                      value={qStart}
                      onChange={(e) => setQStart(e.target.value)}
                      className="h-8 rounded-lg border border-line bg-surface-sunken px-2 text-xs text-content"
                    />
                    <input
                      type="datetime-local"
                      value={qEnd}
                      onChange={(e) => setQEnd(e.target.value)}
                      className="h-8 rounded-lg border border-line bg-surface-sunken px-2 text-xs text-content"
                    />
                    <InputNumber
                      min={1}
                      max={200}
                      value={qLimit}
                      onChange={(v) => setQLimit(v ?? 50)}
                      style={{ width: 90 }}
                      placeholder="条数"
                    />
                    <div className="flex items-center gap-1">
                      <Button
                        size="small"
                        variant={msgOrder === "asc" ? "solid" : "outlined"}
                        onClick={() => switchMsgOrder("asc")}
                      >
                        正序
                      </Button>
                      <Button
                        size="small"
                        variant={msgOrder === "desc" ? "solid" : "outlined"}
                        onClick={() => switchMsgOrder("desc")}
                      >
                        倒序
                      </Button>
                    </div>
                    <Button type="primary" icon={<RefreshCw className="h-3.5 w-3.5" />} loading={queryLoading} onClick={runQuery}>
                      查询消息
                    </Button>
                  </div>
                  <div className="relative flex min-h-0 flex-1 gap-3">
                    <div className="flex min-w-0 flex-1 flex-col">
                      <div className="min-h-0 flex-1 overflow-auto">
                      <table className="w-full border-collapse text-xs">
                        <thead className="sticky top-0 z-10 bg-surface-panel">
                          <tr className="text-content-faint">
                            <th className="border-b border-line px-2 py-1.5 text-right font-normal">Offset</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">时间</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">队列</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">Tag</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">Keys</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">Body</th>
                            <th className="border-b border-line px-2 py-1.5 text-right font-normal">大小</th>
                            <th className="sticky right-0 w-[76px] whitespace-nowrap border-b border-l border-line bg-surface-panel px-2 py-1.5 text-center font-normal">操作</th>
                          </tr>
                        </thead>
                        <tbody>
                          {queryPageRows.map((m) => {
                            const sel = detailMsg && m.messageId === detailMsg.messageId;
                            const body = m.body ?? "";
                            const prettyBody = pretty(body).replace(/\s+/g, " ");
                            const keys = (m.keys ?? []).join(", ");
                            return (
                              <tr
                                key={`${m.messageId}-${m.queueOffset}`}
                                onClick={() => openDetail(m)}
                                className={`group cursor-pointer border-b border-line-subtle text-content hover:bg-surface-raised ${
                                  sel ? "rmq-msg-row-selected" : ""
                                }`}
                              >
                                <td className="px-2 py-1 text-right font-mono">{m.queueOffset}</td>
                                <td className="px-2 py-1 font-mono">{fmtTime(m.bornTimestamp)}</td>
                                <td className="px-2 py-1 font-mono text-content-faint">{m.queueId}</td>
                                <td className="max-w-[120px] truncate px-2 py-1" title={m.tag || "—"}>
                                  {m.tag || "—"}
                                </td>
                                <td className="max-w-[160px] truncate px-2 py-1 font-mono text-primary-light" title={keys}>
                                  {keys || "—"}
                                </td>
                                <td className="max-w-[220px] truncate px-2 py-1 font-mono text-content" title={pretty(body)}>
                                  {prettyBody}
                                </td>
                                <td className="px-2 py-1 text-right font-mono text-content-faint">
                                  {m.size} B
                                </td>
                                <td
                                  className="sticky right-0 w-[76px] border-l border-line-subtle bg-surface-panel px-2 py-1 text-center shadow-[-10px_0_10px_-10px_rgba(0,0,0,0.5)] group-hover:bg-surface-raised"
                                  onClick={(e) => e.stopPropagation()}
                                >
                                  <span className="inline-flex items-center justify-center gap-1">
                                    <button
                                      type="button"
                                      onClick={() => copyText(body, "Body")}
                                      className="cursor-pointer whitespace-nowrap rounded border border-line px-1 py-0.5 text-[11px] hover:border-primary/40 hover:text-primary"
                                    >
                                      复制
                                    </button>
                                  </span>
                                </td>
                              </tr>
                            );
                          })}
                          {queryRows.length === 0 && (
                            <tr>
                              <td colSpan={8} className="px-3 py-8 text-center text-content-faint">
                                {queryLoading ? "查询中…" : "选择主题或填写 MessageId 后查询"}
                              </td>
                            </tr>
                          )}
                        </tbody>
                      </table>
                      </div>
                      <div className="mt-2 flex shrink-0 flex-wrap items-center gap-2 border-t border-line bg-surface-panel px-3 py-1.5 text-xs text-content-muted">
                        <span className="shrink-0 whitespace-nowrap tabular-nums">共 {queryRows.length} 条</span>
                        <Select
                          size="small"
                          value={queryPageSize}
                          onChange={(v) => {
                            setQueryPageSize(v);
                            setQueryPage(1);
                          }}
                          style={{ width: 92 }}
                          options={[10, 20, 50, 100].map((n) => ({ label: `${n} 条/页`, value: n }))}
                        />
                        <div className="ml-auto">
                          <Pager
                            page={safeQueryPage}
                            pages={queryPageCount}
                            disabled={queryLoading}
                            onChange={(p) => setQueryPage(p)}
                          />
                        </div>
                      </div>
                    </div>
                    {detailMsg && (
                      <aside className="absolute right-0 top-0 h-full w-[380px] overflow-auto border-l border-line bg-surface-panel pl-3 shadow-[-10px_0_16px_-10px_rgba(0,0,0,0.35)]">
                        <div className="space-y-3 text-xs">
                          <div className="flex items-center">
                            <span className="text-sm text-content-secondary">
                              消息详情
                            </span>
                            <button
                              type="button"
                              onClick={() => setDetailMsg(null)}
                              className="ml-auto cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-content"
                            >
                              <X className="h-3.5 w-3.5" />
                            </button>
                          </div>

                          <div className="grid grid-cols-[100px_1fr] gap-y-1.5">
                            <span className="text-content-faint">Topic</span>
                            <span className="break-all font-mono">{detailMsg.topic}</span>
                            <span className="text-content-faint">Tag</span>
                            <span className="break-all font-mono">{detailMsg.tag || "—"}</span>
                            <span className="text-content-faint">Keys</span>
                            <span className="break-all font-mono text-primary-light">
                              {(detailMsg.keys ?? []).join(", ") || "—"}
                            </span>
                            <span className="text-content-faint">队列 / Offset</span>
                            <span className="font-mono">
                              {detailMsg.queueId} / {detailMsg.queueOffset}
                            </span>
                            <span className="text-content-faint">物理位点</span>
                            <span className="font-mono">{detailMsg.commitLogOffset}</span>
                            <span className="text-content-faint">生产时间</span>
                            <span className="font-mono">{fmtTime(detailMsg.bornTimestamp)}</span>
                            <span className="text-content-faint">存储时间</span>
                            <span className="font-mono">{fmtTime(detailMsg.storeTimestamp)}</span>
                            <span className="text-content-faint">投递次数</span>
                            <span className="font-mono">{detailMsg.reconsumeTimes}</span>
                            <span className="text-content-faint">Broker</span>
                            <span className="font-mono">{detailMsg.brokerName || "—"}</span>
                            <span className="text-content-faint">生产 Host</span>
                            <span className="font-mono">{detailMsg.bornHost || "—"}</span>
                            <span className="text-content-faint">生产组</span>
                            <span className="font-mono">{detailMsg.producerGroup || "—"}</span>
                            <span className="text-content-faint">MessageId</span>
                            <span className="break-all font-mono">{detailMsg.messageId}</span>
                            <span className="text-content-faint">OffsetMsgId</span>
                            <span className="break-all font-mono">{detailMsg.offsetMsgId || "—"}</span>
                          </div>

                          {detailMsg.properties && Object.keys(detailMsg.properties).length > 0 && (
                            <div>
                              <div className="mb-1 text-content-faint">Properties</div>
                              <div className="flex flex-wrap gap-1">
                                {Object.entries(detailMsg.properties).map(([k, v]) => (
                                  <span
                                    key={k}
                                    className="rounded bg-surface-raised px-1.5 py-0.5 font-mono text-[11px] text-content-secondary"
                                  >
                                    {k}: {v || "—"}
                                  </span>
                                ))}
                              </div>
                            </div>
                          )}

                          <div>
                            <div className="mb-1 flex items-center">
                              <span className="text-content-faint">Body</span>
                              <Button
                                size="small"
                                variant={msgHex ? "solid" : "outlined"}
                                onClick={() => setMsgHex(!msgHex)}
                              >
                                Hex
                              </Button>
                              <button
                                type="button"
                                onClick={() => copyText(detailMsg.body, "Body")}
                                className="ml-auto cursor-pointer rounded border border-line px-1.5 py-0.5 text-[11px] hover:border-primary/40 hover:text-primary"
                              >
                                复制 Body
                              </button>
                            </div>
                            <pre className="max-h-[320px] overflow-auto whitespace-pre-wrap break-all rounded border border-line-subtle bg-surface-panel p-2 font-mono text-content">
                              {msgHex ? hexDump(detailMsg.body) : pretty(detailMsg.body)}
                            </pre>
                          </div>

                          <div>
                            <div className="mb-1 flex items-center">
                              <span className="text-content-faint">消息轨迹</span>
                              {traceLoading && <span className="text-content-faint">加载中…</span>}
                            </div>
                            <div className="space-y-2">
                              {traceStages.map((s, i) => (
                                <div key={i} className="rounded border border-line-subtle bg-surface-panel p-2">
                                  <div className="flex items-center gap-2">
                                    <span className="rounded bg-surface-raised px-1.5 py-0.5 font-mono text-[11px] text-primary-light">
                                      {s.stage}
                                    </span>
                                    <span className="text-content-secondary">{s.event}</span>
                                    {s.group && <span className="font-mono text-content-faint">{s.group}</span>}
                                  </div>
                                  {s.detail && <div className="pt-1 text-content-muted">{s.detail}</div>}
                                  {s.clientAddr && <div className="pt-0.5 font-mono text-content-faint">{s.clientAddr}</div>}
                                </div>
                              ))}
                              {!traceLoading && traceStages.length === 0 && (
                                <div className="text-content-faint">暂无轨迹数据</div>
                              )}
                            </div>
                          </div>
                        </div>
                      </aside>
                    )}
                  </div>
                </div>
              ),
            },
            {
              key: "publish",
              label: "发布消息",
              children: (
                <div className="max-w-xl space-y-3">
                  <AutoComplete
                    style={{ width: "100%" }}
                    placeholder="选择或输入主题名"
                    value={pubTopic}
                    options={topicOptions.map((t) => ({ value: t }))}
                    onChange={setPubTopic}
                    filterOption={(input, opt) =>
                      String(opt?.value ?? "").toLowerCase().includes(input.toLowerCase())
                    }
                  />
                  <Input
                    value={pubTag}
                    onChange={(e) => setPubTag(e.target.value)}
                    placeholder="Tag（可选）"
                  />
                  <Input.TextArea
                    value={pubPayload}
                    onChange={(e) => setPubPayload(e.target.value)}
                    placeholder="消息内容"
                    autoSize={{ minRows: 4, maxRows: 12 }}
                  />
                  <div className="flex items-center gap-3">
                    <span className="text-sm text-content-muted">发送条数</span>
                    <InputNumber min={1} max={1000} value={pubCount} onChange={(v) => setPubCount(v ?? 1)} />
                  </div>
                  <Button type="primary" icon={<Send className="h-4 w-4" />} onClick={publish}>
                    发布
                  </Button>
                </div>
              ),
            },
          ]}
        />

        <Modal
          title="新建主题"
          open={createOpen}
          onOk={submitCreate}
          onCancel={() => setCreateOpen(false)}
          okText="创建"
          cancelText="取消"
        >
          <div className="space-y-3 pt-2">
            <Input
              placeholder="主题名"
              value={newTopic}
              onChange={(e) => setNewTopic(e.target.value)}
            />
            <div className="flex items-center gap-3">
              <span className="text-sm text-content-muted">读队列数</span>
              <InputNumber min={1} max={100} value={newRead} onChange={(v) => setNewRead(v ?? 4)} />
            </div>
            <div className="flex items-center gap-3">
              <span className="text-sm text-content-muted">写队列数</span>
              <InputNumber min={1} max={100} value={newWrite} onChange={(v) => setNewWrite(v ?? 4)} />
            </div>
          </div>
        </Modal>

        <Modal
          title={`重置位点（${statsGroup} / 队列 ${resetStat?.queueId ?? ""}）`}
          open={resetOpen}
          onOk={submitReset}
          onCancel={() => setResetOpen(false)}
          okText="重置"
          cancelText="取消"
        >
          <div className="space-y-3 pt-2">
            <div className="text-xs text-content-muted">
              重置后该队列将从新的位点开始消费，请谨慎操作。
            </div>
            <div className="flex items-center gap-3">
              <span className="text-sm text-content-muted">目标位点</span>
              <InputNumber
                min={0}
                value={resetOffsetVal}
                onChange={(v) => setResetOffsetVal(v ?? 0)}
              />
            </div>
          </div>
        </Modal>

        <Modal
          title={`死信消息（${dlqGroup}）`}
          open={dlqOpen}
          onCancel={() => setDlqOpen(false)}
          footer={null}
          width={860}
        >
          <Table
            rowKey={(_, i) => `dlq-${dlqGroup}-${i}`}
            size="small"
            pagination={false}
            loading={dlqLoading}
            dataSource={dlqRows}
            onRow={(r) => ({ onClick: () => openDetail(r), style: { cursor: "pointer" } })}
            columns={[
              { title: "Offset", dataIndex: "queueOffset", key: "queueOffset", width: 100, align: "right" },
              { title: "时间", dataIndex: "bornTimestamp", key: "bornTimestamp", width: 170, render: (v: string) => fmtTime(v) },
              { title: "Tag", dataIndex: "tag", key: "tag", width: 120, render: (v: string) => v || "—" },
              { title: "Keys", dataIndex: "keys", key: "keys", render: (v: string[]) => (v ?? []).join(", ") || "—" },
              { title: "Body", dataIndex: "body", key: "body", render: (v: string) => pretty(v).replace(/\s+/g, " ") },
              { title: "大小", dataIndex: "size", key: "size", width: 90, align: "right" },
            ]}
            locale={{ emptyText: dlqLoading ? "加载中…" : "暂无死信消息" }}
          />
        </Modal>
      </div>
    </div>
  );
}
