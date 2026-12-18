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
  rmqMessages,
  rmqPublish,
  rmqCreateTopic,
  rmqDeleteTopic,
  rmqGroupStats,
  rmqResetOffset,
  rmqGroupMembers,
  type RmqQueueStat,
  type RmqMember,
  type RmqMessage,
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
  const [msgList, setMsgList] = useState<RmqMessage[]>([]);
  const [msgOrder, setMsgOrder] = useState<"asc" | "desc">("asc");
  const [detailMsg, setDetailMsg] = useState<RmqMessage | null>(null);
  // 本批客户端分页：SDK 不支持位点回翻，分页只作用于已拉取的这批消息
  const [msgPage, setMsgPage] = useState(1);
  const [msgPageSize, setMsgPageSize] = useState(10);
  const [msgFilter, setMsgFilter] = useState("");
  const [msgHex, setMsgHex] = useState(false);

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

  const browse = () => {
    if (!browseTopic.trim()) {
      message.warning("请选择主题");
      return;
    }
    rmqMessages(connId, group.trim(), browseTopic.trim(), 50)
      .then((list) => {
        setMsgList(list);
        setMsgPage(1);
        setDetailMsg(null);
      })
      .catch((e) => toastError("获取消息失败", e));
  };

  const filteredList = useMemo(() => {
    const q = msgFilter.trim().toLowerCase();
    if (!q) return msgList;
    return msgList.filter((m) =>
      [m.topic, m.tag, (m.keys ?? []).join(","), m.body]
        .join("\n")
        .toLowerCase()
        .includes(q)
    );
  }, [msgList, msgFilter]);

  // 仅对当前已拉取的这批消息按时间/位点排序；SDK 不支持从最新位点往回翻页。
  const sortedList = useMemo(() => {
    const arr = [...filteredList];
    arr.sort((a, b) => {
      const ta = new Date(a.bornTimestamp).getTime();
      const tb = new Date(b.bornTimestamp).getTime();
      const c = (ta - tb) || (a.offset - b.offset);
      return msgOrder === "asc" ? c : -c;
    });
    return arr;
  }, [filteredList, msgOrder]);

  const msgPageCount = Math.max(1, Math.ceil(sortedList.length / msgPageSize));
  const safeMsgPage = Math.min(msgPage, msgPageCount);
  const pagedList = useMemo(
    () => sortedList.slice((safeMsgPage - 1) * msgPageSize, safeMsgPage * msgPageSize),
    [sortedList, safeMsgPage, msgPageSize]
  );

  const switchMsgOrder = (o: "asc" | "desc") => {
    setMsgOrder(o);
    setMsgPage(1);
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
                        width: 120,
                        render: (_: unknown, r: Row) => {
                          const name = String(r.name ?? "");
                          return (
                            <Button size="small" onClick={() => loadStats(name, statsTopic)}>
                              查看堆积
                            </Button>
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
                      placeholder="消费组（可选，默认 omni-console-consumer）"
                      style={{ width: 320 }}
                    />
                    <Select
                      showSearch
                      allowClear
                      style={{ width: 240 }}
                      placeholder="选择主题"
                      value={browseTopic || undefined}
                      options={topicOptions.map((t) => ({ label: t, value: t }))}
                      onChange={(v) => setBrowseTopic(v ?? "")}
                    />
                    <Button type="primary" icon={<RefreshCw className="h-3.5 w-3.5" />} onClick={browse}>
                      获取消息
                    </Button>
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
                    <Button variant={msgHex ? "solid" : "outlined"} onClick={() => setMsgHex(!msgHex)}>
                      Hex
                    </Button>
                    <Input
                      value={msgFilter}
                      onChange={(e) => {
                        setMsgFilter(e.target.value);
                        setMsgPage(1);
                      }}
                      placeholder="本批过滤"
                      allowClear
                      style={{ width: 160 }}
                    />
                  </div>
                  <div className="flex min-h-0 flex-1 gap-3">
                    <div className="flex min-w-0 flex-1 flex-col">
                      <div className="min-h-0 flex-1 overflow-auto">
                      <table className="w-full border-collapse text-xs">
                        <thead className="sticky top-0 z-10 bg-surface-panel">
                          <tr className="text-content-faint">
                            <th className="border-b border-line px-2 py-1.5 text-right font-normal">Offset</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">时间</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">Tag</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">Keys</th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">Body</th>
                            <th className="border-b border-line px-2 py-1.5 text-right font-normal">大小</th>
                            <th className="sticky right-0 w-[76px] whitespace-nowrap border-b border-l border-line bg-surface-panel px-2 py-1.5 text-center font-normal">操作</th>
                          </tr>
                        </thead>
                        <tbody>
                          {pagedList.map((m) => {
                            const sel = detailMsg && m.messageId === detailMsg.messageId;
                            const body = m.body ?? "";
                            const prettyBody = pretty(body).replace(/\s+/g, " ");
                            const keys = (m.keys ?? []).join(", ");
                            return (
                              <tr
                                key={m.messageId}
                                onClick={() => setDetailMsg(m)}
                                className={`group cursor-pointer border-b border-line-subtle text-content hover:bg-surface-raised ${
                                  sel ? "rmq-msg-row-selected" : ""
                                }`}
                              >
                                <td className="px-2 py-1 text-right font-mono">{m.offset}</td>
                                <td className="px-2 py-1 font-mono">{fmtTime(m.bornTimestamp)}</td>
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
                                  {new TextEncoder().encode(body).length} B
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
                          {msgList.length === 0 && (
                            <tr>
                              <td colSpan={7} className="px-3 py-8 text-center text-content-faint">
                                选择主题后获取消息
                              </td>
                            </tr>
                          )}
                        </tbody>
                      </table>
                      </div>
                      {msgList.length > 0 && sortedList.length === 0 && (
                        <div className="py-6 text-center text-xs text-content-faint">没有命中过滤条件的消息</div>
                      )}
                      {sortedList.length > 0 && (
                        <div className="mt-2 flex shrink-0 flex-wrap items-center gap-2 border-t border-line bg-surface-panel px-3 py-1.5 text-xs text-content-muted">
                          <span className="shrink-0 whitespace-nowrap tabular-nums">
                            共 {sortedList.length} 条 · 第 {safeMsgPage} / {msgPageCount} 页
                          </span>
                          <span className="flex shrink-0 items-center gap-1">
                            <span className="text-content-faint">每页</span>
                            <Select
                              size="small"
                              value={msgPageSize}
                              onChange={(v: number) => {
                                setMsgPageSize(v);
                                setMsgPage(1);
                              }}
                              style={{ width: 84 }}
                              options={[10, 20, 50].map((n) => ({ value: n, label: `${n} 条` }))}
                            />
                          </span>
                          <Pager className="ml-auto" page={safeMsgPage} pages={msgPageCount} onChange={setMsgPage} />
                        </div>
                      )}
                    </div>
                    {detailMsg && (
                      <aside className="sticky top-0 h-full w-[360px] shrink-0 self-start overflow-auto border-l border-line pl-3">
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

                          <div className="grid grid-cols-[80px_1fr] gap-y-1.5">
                            <span className="text-content-faint">Topic</span>
                            <span className="break-all font-mono">
                              {detailMsg.topic}
                            </span>
                            <span className="text-content-faint">Tag</span>
                            <span className="break-all font-mono">
                              {detailMsg.tag || "—"}
                            </span>
                            <span className="text-content-faint">Keys</span>
                            <span className="break-all font-mono text-primary-light">
                              {(detailMsg.keys ?? []).join(", ") || "—"}
                            </span>
                            <span className="text-content-faint">Offset</span>
                            <span className="font-mono">{detailMsg.offset}</span>
                            <span className="text-content-faint">时间</span>
                            <span className="font-mono">
                              {fmtTime(detailMsg.bornTimestamp)}
                            </span>
                            <span className="text-content-faint">投递次数</span>
                            <span className="font-mono">{detailMsg.attempt}</span>
                            <span className="text-content-faint">MessageId</span>
                            <span className="break-all font-mono">
                              {detailMsg.messageId}
                            </span>
                          </div>

                          {detailMsg.properties &&
                            Object.keys(detailMsg.properties).length > 0 && (
                              <div>
                                <div className="mb-1 text-content-faint">
                                  Properties
                                </div>
                                <div className="flex flex-wrap gap-1">
                                  {Object.entries(detailMsg.properties).map(
                                    ([k, v]) => (
                                      <span
                                        key={k}
                                        className="rounded bg-surface-raised px-1.5 py-0.5 font-mono text-[11px] text-content-secondary"
                                      >
                                        {k}: {v || "—"}
                                      </span>
                                    )
                                  )}
                                </div>
                              </div>
                            )}

                          <div>
                            <div className="mb-1 flex items-center">
                              <span className="text-content-faint">Body</span>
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
      </div>
    </div>
  );
}
