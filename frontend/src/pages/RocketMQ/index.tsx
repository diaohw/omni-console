import { toastError } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import ConnOffline from "../../components/ui/ConnOffline";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import {
  ArrowDownWideNarrow,
  ArrowUpNarrowWide,
  ChevronDown,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Send,
  SlidersHorizontal,
  Trash2,
  X,
} from "lucide-react";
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
  rmqStartBatch,
  rmqCancelBatch,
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
import {
  type BatchJob,
  openBatchStream,
  awaitBatchTerminal,
  BatchWaitError,
  BATCH_STREAM_RECONNECT_GRACE_MS,
} from "../../api/batch";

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

// 列表用的紧凑时间：去掉年份并补零，保证定宽不折行
function fmtTimeShort(iso: string): string {
  if (!iso) return "—";
  const ms = new Date(iso).getTime();
  if (Number.isNaN(ms)) return iso;
  const d = new Date(ms);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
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
  /** 高级筛选面板默认收起，避免首屏被 9 个控件挤满 */
  const [advOpen, setAdvOpen] = useState(false);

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
  const [pubAdvOpen, setPubAdvOpen] = useState(false);
  const [pubRate, setPubRate] = useState(0);

  // 循环发送：定时器在前端，关页即停；开关只决定主按钮走不走循环
  const [loopMode, setLoopMode] = useState(false);
  const [loopCfg, setLoopCfg] = useState({
    intervalSec: 5,
    totalLimit: 1000,
    maxRounds: 0,
    failLimit: 5,
  });
  const [loopStat, setLoopStat] = useState({
    running: false,
    rounds: 0,
    sent: 0,
    failed: 0,
    reason: "",
  });
  const [batchJob, setBatchJob] = useState<BatchJob | null>(null);
  const [batchStarting, setBatchStarting] = useState(false);
  const loopToken = useRef<{ stop: boolean; ac: AbortController; unmounted: boolean } | null>(null);

  const [createOpen, setCreateOpen] = useState(false);
  const [newTopic, setNewTopic] = useState("");
  const [newRead, setNewRead] = useState(4);
  const [newWrite, setNewWrite] = useState(4);

  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);

  const reloadTopics = useCallback(() => {
    if (!connId) return;
    rmqTopics(connId)
      .then(setTopics)
      .catch((e) => {
        if (isOfflineError(e)) setOffline(true);
        else toastError(e);
      });
  }, [connId]);

  const reloadGroups = useCallback(() => {
    if (!connId) return;
    rmqGroups(connId)
      .then(setGroups)
      .catch((e) => {
        if (isOfflineError(e)) setOffline(true);
        else toastError(e);
      });
  }, [connId]);

  const reloadAll = useCallback(() => {
    setOffline(false);
    reloadTopics();
    reloadGroups();
  }, [reloadTopics, reloadGroups]);

  useEffect(() => {
    if (!connId) return;
    reloadAll();
  }, [connId, reloadAll]);

  // 页面卸载时停掉前端循环并中止等待（只关闭前端 SSE/定时器，后端正在跑的那一轮仍会自然结束）
  useEffect(() => {
    return () => {
      const t = loopToken.current;
      if (!t) return;
      t.unmounted = true;
      t.stop = true;
      t.ac.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 批量任务运行中经 SSE 推送进度；断线自动重连，终态后流自动关闭
  useEffect(() => {
    if (!connId || !batchJob || batchJob.status !== "running") return;
    const close = openBatchStream("rocketmq", connId, batchJob.id, setBatchJob, {
      reconnectGraceMs: BATCH_STREAM_RECONNECT_GRACE_MS,
      onError: (info) => {
        if (!info.willRetry) {
          toastError(
            "批量任务进度连接已断开，无法确认任务结果；任务可能仍在后台执行，请稍后刷新状态"
          );
        }
      },
    });
    return close;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId, batchJob?.id, batchJob?.status]);

  // 本批拉取结果的前端分页切片（后端已按时间/位点排序）。
  // 必须写在下面的早退分支之前：hooks 顺序不能因连接缺失/离线而改变。
  const queryPageCount = Math.max(1, Math.ceil(queryRows.length / queryPageSize));
  const safeQueryPage = Math.min(queryPage, queryPageCount);
  const queryPageRows = useMemo(
    () => queryRows.slice((safeQueryPage - 1) * queryPageSize, safeQueryPage * queryPageSize),
    [queryRows, safeQueryPage, queryPageSize]
  );

  // 首次拿到主题列表时选中第一个，供队列/消费组视图使用
  useEffect(() => {
    if (!statsTopic && topics.length > 0) {
      setStatsTopic(String(topics[0].name ?? ""));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [topics]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  if (offline) {
    return (
      <div className="flex h-full flex-col">
        <ConnBar conn={conn} />
        <ConnOffline onRetry={reloadAll} />
      </div>
    );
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

  const runQuery = (orderOverride?: "asc" | "desc") => {
    const order = orderOverride ?? msgOrder;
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
      order,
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

  // 排序是后端参数，切换后按新顺序重查，否则列表看起来没有反应
  const switchMsgOrder = (o: "asc" | "desc") => {
    if (o === msgOrder) return;
    setMsgOrder(o);
    setQueryPage(1);
    if (browseTopic.trim() || qMsgId.trim()) runQuery(o);
  };

  /** 除主题外的筛选条件计数，用于在收起时提示「有隐藏条件」 */
  const advFilterCount = [qMsgId, group, qKey, qTag, qStart, qEnd].filter((v) => v.trim()).length;

  const clearAdvFilters = () => {
    setQMsgId("");
    setQKey("");
    setQTag("");
    setQStart("");
    setQEnd("");
    setQLimit(50);
  };

  // 可中止的延时：取消/卸载时立即醒来，不把定时器留在后台
  const sleep = (ms: number, signal?: AbortSignal) =>
    new Promise<void>((r) => {
      if (signal?.aborted) {
        r();
        return;
      }
      const done = () => {
        window.clearTimeout(timer);
        signal?.removeEventListener("abort", done);
        r();
      };
      const timer = window.setTimeout(done, ms);
      signal?.addEventListener("abort", done, { once: true });
    });
  const errText = (e: unknown): string => (e instanceof Error ? e.message : String(e));

  const buildBatchReq = (count: number) => ({
    topic: pubTopic.trim(),
    tag: pubTag.trim(),
    payload: pubPayload,
    count,
    rate: pubRate,
  });

  const publish = () => {
    if (!pubTopic.trim() || !pubPayload.trim()) {
      message.warning("请输入主题与消息内容");
      return;
    }
    rmqPublish(connId, pubTopic.trim(), pubTag.trim(), pubPayload, 1)
      .then((r) => {
        message.success(`已发布 ${r.sent} 条`);
        setPubPayload("");
      })
      .catch((e) => toastError("发布失败", e));
  };

  // 启动一个后台批量投递任务，返回任务快照；失败返回 null。
  const runBatch = async (): Promise<BatchJob | null> => {
    if (!pubTopic.trim() || !pubPayload.trim()) {
      message.warning("请输入主题与消息内容");
      return null;
    }
    setBatchStarting(true);
    try {
      const job = await rmqStartBatch(connId, buildBatchReq(pubCount));
      setBatchJob(job);
      return job;
    } catch (e) {
      toastError("启动批量投递失败", e);
      return null;
    } finally {
      setBatchStarting(false);
    }
  };

  const stopLoop = () => {
    const t = loopToken.current;
    if (!t) return;
    t.stop = true;
    t.ac.abort();
  };

  // 循环发送：每轮投一个后台任务、SSE 等到终态、按终止条件决定是否进入下一轮。
  // 定时器完全在前端，页面卸载/刷新即中止；"停止循环"会取消当前这一轮的后台任务。
  const runLoop = async () => {
    if (!pubTopic.trim() || !pubPayload.trim()) {
      message.warning("请输入主题与消息内容");
      return;
    }
    const cfg = { ...loopCfg };
    const ac = new AbortController();
    const token = { stop: false, ac, unmounted: false };
    loopToken.current = token;
    let rounds = 0;
    let sent = 0;
    let failed = 0;
    let failStreak = 0;
    setLoopStat({ running: true, rounds: 0, sent: 0, failed: 0, reason: "" });

    // 用户主动停止：释放 running 并取消当前后台任务；取消失败要提示，不能静默吞掉
    const stopNow = async (jobId: string) => {
      setLoopStat({ running: false, rounds, sent, failed, reason: "手动停止" });
      try {
        await rmqCancelBatch(connId, jobId);
      } catch (e) {
        if (!token.unmounted) toastError("取消失败", e);
      }
    };

    try {
      while (!token.stop) {
        const countThisRound = Math.max(
          1,
          Math.min(pubCount, Math.ceil((cfg.totalLimit - sent) / 1))
        );
        let cur: BatchJob;
        try {
          cur = await rmqStartBatch(connId, buildBatchReq(countThisRound));
        } catch (e) {
          if (token.stop) break;
          failStreak += 1;
          const msg = errText(e);
          if (failStreak >= cfg.failLimit) {
            setLoopStat({ running: false, rounds, sent, failed, reason: `连续 ${failStreak} 轮启动失败：${msg}` });
            return;
          }
          setLoopStat({ running: true, rounds, sent, failed, reason: `本轮启动失败（${msg}），${cfg.intervalSec}s 后重试` });
          await sleep(cfg.intervalSec * 1000, ac.signal);
          continue;
        }
        if (token.stop) {
          // 启动请求返回前用户已点停止：取消刚创建的任务，不再等终态
          if (!token.unmounted) await stopNow(cur.id);
          return;
        }
        setBatchJob(cur);
        try {
          cur = await awaitBatchTerminal("rocketmq", connId, cur.id, setBatchJob, {
            job: cur,
            signal: ac.signal,
          });
        } catch (e) {
          if (e instanceof BatchWaitError && e.code === "aborted") {
            if (!token.unmounted) await stopNow(cur.id);
            return;
          }
          if (token.stop) {
            // 停止与断流同时发生：仍要取消这一轮，别把任务留在后台
            if (!token.unmounted) await stopNow(cur.id);
            return;
          }
          // 超时/进度流中断只代表"没等到终态"，任务可能仍在后台执行，不累计失败轮次
          toastError("等待批量任务结束失败", e);
          setLoopStat({ running: false, rounds, sent, failed, reason: errText(e) });
          return;
        }
        if (token.stop) {
          if (!token.unmounted) await stopNow(cur.id);
          return;
        }
        rounds += 1;
        sent += cur.sent;
        failed += cur.failed;
        failStreak =
          cur.status === "error" || (cur.total > 0 && cur.failed >= cur.total)
            ? failStreak + 1
            : 0;

        let reason = "";
        if (sent >= cfg.totalLimit) reason = `达到总量上限 ${cfg.totalLimit} 条`;
        else if (cfg.maxRounds > 0 && rounds >= cfg.maxRounds) reason = `达到轮次上限 ${cfg.maxRounds} 轮`;
        else if (failStreak >= cfg.failLimit) reason = "连续轮次投递失败";

        if (reason) {
          setLoopStat({ running: false, rounds, sent, failed, reason });
          message.info(`循环发送结束：${reason}`);
          return;
        }
        setLoopStat({ running: true, rounds, sent, failed, reason: `下一轮将在 ${cfg.intervalSec}s 后开始` });

        await sleep(cfg.intervalSec * 1000, ac.signal);
      }
      if (!token.unmounted) {
        setLoopStat((s) => ({ ...s, running: false, reason: "手动停止" }));
      }
    } catch (e) {
      // 兜底：任何意外异常都要释放 running，并让用户看到原因
      if (!token.unmounted) {
        toastError("循环发送异常", e);
        setLoopStat({ running: false, rounds, sent, failed, reason: errText(e) });
      }
    } finally {
      // 只由"仍是当前循环"的实例收尾：旧循环取消期间用户已开始新循环时，不能把新循环的 running 关掉
      if (loopToken.current === token) {
        loopToken.current = null;
        if (!token.unmounted) {
          setLoopStat((s) =>
            s.running ? { ...s, running: false, reason: s.reason || "循环已结束" } : s
          );
        }
      }
    }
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
                <div className="flex min-h-0 flex-1 flex-col gap-2">
                  {/* 主行：主题 → 查询 → 排序 → 筛选入口 */}
                  <div className="flex shrink-0 flex-wrap items-center gap-2">
                    <Select
                      showSearch
                      allowClear
                      style={{ width: 220 }}
                      placeholder="选择主题"
                      value={browseTopic || undefined}
                      options={topicOptions.map((t) => ({ label: t, value: t }))}
                      onChange={(v) => setBrowseTopic(v ?? "")}
                    />
                    <Button
                      type="primary"
                      icon={<Search className="h-3.5 w-3.5" />}
                      loading={queryLoading}
                      onClick={() => runQuery()}
                    >
                      查询消息
                    </Button>
                    <Button
                      size="small"
                      icon={<ArrowUpNarrowWide className="h-3.5 w-3.5" />}
                      variant={msgOrder === "asc" ? "solid" : "outlined"}
                      onClick={() => switchMsgOrder("asc")}
                    >
                      正序
                    </Button>
                    <Button
                      size="small"
                      icon={<ArrowDownWideNarrow className="h-3.5 w-3.5" />}
                      variant={msgOrder === "desc" ? "solid" : "outlined"}
                      onClick={() => switchMsgOrder("desc")}
                    >
                      倒序
                    </Button>
                    <Button
                      size="small"
                      variant={advOpen ? "solid" : "outlined"}
                      icon={<SlidersHorizontal className="h-3.5 w-3.5" />}
                      onClick={() => setAdvOpen(!advOpen)}
                    >
                      筛选{advFilterCount > 0 ? `（${advFilterCount}）` : ""}
                      <ChevronDown
                        className={`h-3 w-3 transition-transform ${advOpen ? "rotate-180" : ""}`}
                      />
                    </Button>
                    {queryRows.length > 0 && (
                      <span className="ml-auto shrink-0 whitespace-nowrap text-[11px] tabular-nums text-content-faint">
                        {queryRows.length} 条结果
                      </span>
                    )}
                  </div>

                  {/* 高级筛选：默认收起，避免首屏拥挤 */}
                  {advOpen && (
                    <div className="shrink-0 rounded-lg border border-line bg-surface-panel p-2">
                      <div className="flex flex-wrap items-center gap-2">
                        <Input
                          value={qMsgId}
                          onChange={(e) => setQMsgId(e.target.value)}
                          placeholder="MessageId（精确查询）"
                          allowClear
                          style={{ width: 220 }}
                        />
                        <Input
                          value={group}
                          onChange={(e) => setGroup(e.target.value)}
                          placeholder="消费组（轨迹用）"
                          allowClear
                          style={{ width: 180 }}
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
                        <div className="flex items-center gap-1">
                          <input
                            type="datetime-local"
                            value={qStart}
                            onChange={(e) => setQStart(e.target.value)}
                            className="h-8 rounded-lg border border-line bg-surface-sunken px-2 text-xs text-content"
                          />
                          <span className="text-xs text-content-faint">~</span>
                          <input
                            type="datetime-local"
                            value={qEnd}
                            onChange={(e) => setQEnd(e.target.value)}
                            className="h-8 rounded-lg border border-line bg-surface-sunken px-2 text-xs text-content"
                          />
                        </div>
                        <div className="flex items-center gap-1.5">
                          <InputNumber
                            min={1}
                            max={200}
                            value={qLimit}
                            onChange={(v) => setQLimit(v ?? 50)}
                            style={{ width: 84 }}
                          />
                          <span className="whitespace-nowrap text-[11px] text-content-faint">条</span>
                        </div>
                        <Button size="small" onClick={clearAdvFilters}>
                          清空条件
                        </Button>
                      </div>
                    </div>
                  )}
                  <div className="relative flex min-h-0 flex-1 gap-3">
                    <div className="flex min-w-0 flex-1 flex-col">
                      <div className="min-h-0 flex-1 overflow-auto">
                      <table className="w-full border-collapse text-xs">
                        <thead className="sticky top-0 z-10 bg-surface-panel">
                          <tr className="text-[11px] font-normal text-content-faint">
                            <th className="w-[64px] whitespace-nowrap border-b border-line px-2 py-1.5 text-right font-normal">
                              Offset
                            </th>
                            <th className="w-[112px] whitespace-nowrap border-b border-line px-2 py-1.5 text-left font-normal">
                              时间
                            </th>
                            <th className="w-[44px] whitespace-nowrap border-b border-line px-2 py-1.5 text-center font-normal">
                              队列
                            </th>
                            <th className="w-[100px] whitespace-nowrap border-b border-line px-2 py-1.5 text-left font-normal">
                              Tag
                            </th>
                            <th className="w-[140px] whitespace-nowrap border-b border-line px-2 py-1.5 text-left font-normal">
                              Keys
                            </th>
                            <th className="border-b border-line px-2 py-1.5 text-left font-normal">Body</th>
                            <th className="w-[64px] whitespace-nowrap border-b border-line px-2 py-1.5 text-right font-normal">
                              大小
                            </th>
                            <th className="sticky right-0 w-[64px] whitespace-nowrap border-b border-l border-line bg-surface-panel px-2 py-1.5 text-center font-normal">
                              操作
                            </th>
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
                                <td className="whitespace-nowrap px-2 py-1 text-right font-mono tabular-nums text-content-secondary">
                                  {m.queueOffset}
                                </td>
                                <td
                                  className="whitespace-nowrap px-2 py-1 font-mono tabular-nums text-content-muted"
                                  title={fmtTime(m.bornTimestamp)}
                                >
                                  {fmtTimeShort(m.bornTimestamp)}
                                </td>
                                <td className="whitespace-nowrap px-2 py-1 text-center font-mono text-content-faint">
                                  {m.queueId}
                                </td>
                                <td className="max-w-[100px] truncate px-2 py-1" title={m.tag || "—"}>
                                  {m.tag || <span className="text-content-faint">—</span>}
                                </td>
                                <td
                                  className="max-w-[140px] truncate px-2 py-1 font-mono text-primary-light"
                                  title={keys}
                                >
                                  {keys || <span className="text-content-faint">—</span>}
                                </td>
                                <td className="max-w-[280px] truncate px-2 py-1 font-mono text-content" title={pretty(body)}>
                                  {prettyBody}
                                </td>
                                <td className="whitespace-nowrap px-2 py-1 text-right font-mono tabular-nums text-content-faint">
                                  {m.size} B
                                </td>
                                <td
                                  className="sticky right-0 w-[64px] whitespace-nowrap border-l border-line-subtle bg-surface-panel px-2 py-1 text-center shadow-[-10px_0_10px_-10px_rgba(0,0,0,0.5)] group-hover:bg-surface-raised"
                                  onClick={(e) => e.stopPropagation()}
                                >
                                  <span className="inline-flex items-center justify-center">
                                    <button
                                      type="button"
                                      onClick={() => copyText(body, "Body")}
                                      className="cursor-pointer whitespace-nowrap rounded border border-line px-1.5 py-0.5 text-[11px] text-content-muted hover:border-primary/40 hover:text-primary"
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
                              <td colSpan={8} className="px-3 py-10 text-center">
                                {queryLoading ? (
                                  <span className="text-content-faint">查询中…</span>
                                ) : (
                                  <div className="space-y-1">
                                    <div className="text-content-muted">还没有查询结果</div>
                                    <div className="text-[11px] text-content-faint">
                                      选择主题后点「查询消息」，或展开「筛选」按 MessageId / Key / Tag / 时间范围精确查找
                                    </div>
                                  </div>
                                )}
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
                      <aside className="absolute right-0 top-0 flex h-full w-[380px] flex-col overflow-hidden rounded-l-lg border-l border-line bg-surface-panel shadow-[-10px_0_16px_-10px_rgba(0,0,0,0.35)]">
                        <div className="flex shrink-0 items-center gap-2 border-b border-line px-3 py-2">
                          <span className="text-sm text-content">消息详情</span>
                          <span className="rounded bg-surface-raised px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-content-faint">
                            #{detailMsg.queueOffset}
                          </span>
                          <button
                            type="button"
                            onClick={() => setDetailMsg(null)}
                            className="ml-auto cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-content"
                          >
                            <X className="h-3.5 w-3.5" />
                          </button>
                        </div>
                        <div className="min-h-0 flex-1 space-y-3 overflow-auto p-3 text-xs">
                          <div className="grid grid-cols-[88px_1fr] gap-y-1.5">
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
                <div className="max-w-3xl space-y-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-xs font-medium text-content">发布消息</span>
                    <span className="text-[11px] text-content-faint">向 RocketMQ 主题投递消息，Tag 可选</span>
                  </div>

                  <div className="max-w-3xl space-y-2.5 rounded-lg border border-line-subtle bg-surface-panel p-3">
                    <div className="grid grid-cols-1 gap-2.5 md:grid-cols-[minmax(0,1fr)_240px]">
                      <div>
                        <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                          主题 <span className="text-danger">*</span>
                        </div>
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
                      </div>
                      <div>
                        <div className="mb-1 text-xs text-content-muted">Tag（可选）</div>
                        <Input
                          value={pubTag}
                          onChange={(e) => setPubTag(e.target.value)}
                          placeholder="Tag"
                        />
                      </div>
                    </div>

                    <div
                      onKeyDown={(e) => {
                        if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                          e.preventDefault();
                          if (pubAdvOpen) {
                            if (batchJob?.status === "running") return;
                            runBatch();
                          } else {
                            publish();
                          }
                        }
                      }}
                    >
                      <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                        消息内容 <span className="text-danger">*</span>
                        <span className="ml-auto text-[10px] text-content-faint">
                          {pubPayload.length} 字符 · Ctrl+Enter {pubAdvOpen ? "投递" : "发布"}
                        </span>
                      </div>
                      <Input.TextArea
                        value={pubPayload}
                        onChange={(e) => setPubPayload(e.target.value)}
                        onKeyDown={(e) => {
                          if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                            e.preventDefault();
                            if (pubAdvOpen) {
                              if (batchJob?.status === "running") return;
                              runBatch();
                            } else {
                              publish();
                            }
                          }
                        }}
                        placeholder="消息内容"
                        autoSize={{ minRows: 8, maxRows: 18 }}
                        className="font-mono"
                      />
                      {pubAdvOpen && (
                        <div className="mt-1 text-[10px] text-content-faint">
                          批量投递时这条内容作为模板，可用{" "}
                          {"{{seq}} {{uuid}} {{ts}} {{target}}"} 占位符；留空将投递空内容
                        </div>
                      )}
                    </div>

                    <div className="relative flex items-center justify-center py-1">
                      <div className="absolute inset-x-0 top-1/2 h-px bg-line-subtle" />
                      <button
                        type="button"
                        title="高级设置"
                        onClick={() => setPubAdvOpen((o) => !o)}
                        className={`relative z-10 flex cursor-pointer items-center gap-1 rounded-full border bg-surface-panel px-2.5 py-[3px] text-[11px] shadow-sm transition-colors ${
                          pubAdvOpen
                            ? "border-primary/40 text-primary"
                            : "border-line text-content-muted hover:border-primary/40 hover:text-primary"
                        }`}
                      >
                        高级设置
                        <ChevronDown className={`h-3 w-3 transition-transform ${pubAdvOpen ? "rotate-180" : ""}`} />
                      </button>
                    </div>

                    {pubAdvOpen && (
                      <div className="space-y-2.5 rounded border border-line-subtle bg-surface-raised p-2">
                        <div className="grid grid-cols-2 gap-2">
                          <div>
                            <div className="mb-1 text-xs text-content-muted">投递条数</div>
                            <InputNumber
                              min={1}
                              max={5000}
                              value={pubCount}
                              onChange={(v) => setPubCount(v ?? 1)}
                              style={{ width: "100%" }}
                            />
                          </div>
                          <div>
                            <div className="mb-1 text-xs text-content-muted">速率（条/秒，0 不限）</div>
                            <InputNumber
                              min={0}
                              max={5000}
                              value={pubRate}
                              onChange={(v) => setPubRate(v ?? 0)}
                              style={{ width: "100%" }}
                            />
                          </div>
                        </div>

                        {/* 循环发送：定时器在前端，关页面即停；开关只决定下方主按钮走不走循环 */}
                        <div className="rounded border border-line-subtle">
                          <div className="flex items-center gap-1.5 px-2 pb-0.5 pt-1.5 text-[11px] text-content-muted">
                            <label className="flex cursor-pointer items-center gap-1.5">
                              <input
                                type="checkbox"
                                checked={loopMode}
                                disabled={loopStat.running}
                                onChange={(e) => setLoopMode(e.target.checked)}
                              />
                              循环发送
                            </label>
                            <span className="text-[10px] text-content-faint">
                              定时器在前端，关闭或刷新本页即停
                            </span>
                          </div>
                          <div className="grid grid-cols-2 gap-2 px-2 pt-1">
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">间隔（秒）</div>
                              <InputNumber
                                min={1}
                                max={3600}
                                value={loopCfg.intervalSec}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, intervalSec: v ?? 5 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">总量上限（条）</div>
                              <InputNumber
                                min={1}
                                max={2000000}
                                value={loopCfg.totalLimit}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, totalLimit: v ?? 1000 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">最大轮次（0 不限）</div>
                              <InputNumber
                                min={0}
                                max={100000}
                                value={loopCfg.maxRounds}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, maxRounds: v ?? 0 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">连续失败即止</div>
                              <InputNumber
                                min={1}
                                max={100}
                                value={loopCfg.failLimit}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, failLimit: v ?? 5 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                          </div>
                          <div className="flex flex-wrap items-center gap-2 px-2 pb-2 pt-1.5">
                            {loopStat.rounds > 0 || loopStat.running || loopStat.reason ? (
                              <span className="text-[10px] text-content-muted">
                                第 {loopStat.rounds} 轮 ｜ 已发 {loopStat.sent} 条
                                {loopStat.failed > 0 && (
                                  <span className="text-danger">（失败 {loopStat.failed}）</span>
                                )}
                                {loopStat.reason && (
                                  <span className="text-content-faint"> ｜ {loopStat.reason}</span>
                                )}
                              </span>
                            ) : (
                              <span className="text-[10px] text-content-faint">
                                每轮按上方参数发一次，达到任一条件即停止
                              </span>
                            )}
                          </div>
                        </div>
                      </div>
                    )}

                    <div className="flex flex-wrap items-center gap-2 pt-0.5">
                      {pubAdvOpen ? (
                        <>
                          {loopStat.running ? (
                            <Button variant="outlined" danger onClick={stopLoop}>
                              停止循环
                            </Button>
                          ) : batchJob?.status === "running" ? (
                            <Button
                              variant="outlined"
                              danger
                              onClick={() =>
                                rmqCancelBatch(connId, batchJob.id).catch((e) =>
                                  toastError("取消失败", e)
                                )
                              }
                            >
                              取消
                            </Button>
                          ) : (
                            <Button
                              type="primary"
                              icon={loopMode ? <RotateCcw className="h-4 w-4" /> : <Send className="h-4 w-4" />}
                              loading={batchStarting}
                              disabled={!pubTopic.trim() || !pubPayload.trim()}
                              onClick={loopMode ? runLoop : runBatch}
                            >
                              {loopMode ? "开始循环投递" : "批量投递"}
                            </Button>
                          )}
                        </>
                      ) : (
                        <Button
                          type="primary"
                          icon={<Send className="h-4 w-4" />}
                          onClick={publish}
                          disabled={!pubTopic.trim() || !pubPayload.trim()}
                        >
                          发布
                        </Button>
                      )}
                      <Button
                        variant="outlined"
                        disabled={!pubTopic && !pubPayload}
                        onClick={() => {
                          setPubTopic("");
                          setPubTag("");
                          setPubPayload("");
                          setPubCount(1);
                          setPubRate(0);
                          setLoopMode(false);
                        }}
                      >
                        清空
                      </Button>
                      <span className="ml-auto text-[11px] text-content-faint">
                        {!pubTopic.trim() || !pubPayload.trim()
                          ? "先填写主题与消息内容"
                          : batchJob?.status === "running"
                            ? `投递中：已发 ${batchJob.sent} / ${batchJob.total} 条`
                            : pubAdvOpen
                              ? loopMode
                                ? `每轮 ${pubCount} 条，间隔 ${loopCfg.intervalSec}s，上限 ${loopCfg.totalLimit} 条${loopCfg.maxRounds > 0 ? ` / ${loopCfg.maxRounds} 轮` : ""}`
                                : `将投递 ${pubCount} 条（单次上限 5000 条）`
                              : "将发布 1 条消息"}
                      </span>
                    </div>
                  </div>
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
