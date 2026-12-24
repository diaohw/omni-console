import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import {
  App,
  Button,
  Checkbox,
  Drawer,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Upload,
} from "antd";
import {
  ChevronDown,
  Download,
  Eraser,
  Link2,
  Plus,
  RefreshCw,
  RotateCcw,
  Send,
  Trash2,
  UploadCloud,
  X,
} from "lucide-react";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import StatTile from "../../components/ui/StatTile";
import Pager from "../../components/domain/Pager";
import { toastError } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import ConnOffline from "../../components/ui/ConnOffline";
import { cn } from "../../lib/cn";
import { rmq, type RmqRow } from "../../api/rabbitmq";
import {
  type BatchJob,
  openBatchStream,
  awaitBatchTerminal,
  BatchWaitError,
  BATCH_STREAM_RECONNECT_GRACE_MS,
} from "../../api/batch";

type Row = RmqRow;

// 功能分组：一级下划线页签切换域，二级保留原有胶囊页签，避免 18 个叶子平铺一行溢出
const TAB_GROUPS: { key: string; label: string; tabs: string[] }[] = [
  { key: "overview", label: "概览", tabs: ["overview"] },
  {
    key: "topology",
    label: "消息拓扑",
    tabs: ["connections", "channels", "exchanges", "queues", "bindings", "messages"],
  },
  {
    key: "access",
    label: "访问控制",
    tabs: ["vhosts", "users", "permissions", "topic-permissions"],
  },
  {
    key: "policy",
    label: "策略与限额",
    tabs: ["policies", "operator-policies", "parameters", "user-limits", "vhost-limits"],
  },
  // 调试类操作：消息发布单独成页签，不混在拓扑浏览里
  { key: "publish", label: "发布消息", tabs: ["publish"] },
  { key: "definitions", label: "定义", tabs: ["definitions"] },
];

// ---------- 取值辅助 ----------

const str = (v: unknown): string => (v == null ? "" : String(v));
const num = (v: unknown): number => (typeof v === "number" ? v : Number(v) || 0);
const rowStr = (r: Row, k: string) => str(r[k]);

function fmtNum(v: unknown): string {
  const n = num(v);
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

function prettyJson(v: unknown): string {
  if (v == null) return "—";
  if (typeof v === "string") return v;
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
}

// 载荷看起来像 JSON 就格式化，否则原样返回——纯文本消息不该被被动改写
function prettyPayload(v: unknown): string {
  const t = v == null ? "" : String(v);
  const trim = t.trim();
  if (
    (trim.startsWith("{") && trim.endsWith("}")) ||
    (trim.startsWith("[") && trim.endsWith("]"))
  ) {
    try {
      return JSON.stringify(JSON.parse(trim), null, 2);
    } catch {
      return t;
    }
  }
  return t;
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

function payloadSize(v: unknown): number {
  return new TextEncoder().encode(v == null ? "" : String(v)).length;
}

function parseArgs(text: string): Record<string, unknown> {
  const t = text.trim();
  if (!t) return {};
  try {
    const parsed = JSON.parse(t);
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
  } catch {
    throw new Error("arguments 不是合法 JSON");
  }
}

function argText(args: unknown): string {
  if (!args || typeof args !== "object") return "—";
  const entries = Object.entries(args as Record<string, unknown>);
  if (entries.length === 0) return "—";
  return entries.map(([k, v]) => `${k}=${str(v)}`).join(", ");
}

const EXCHANGE_TYPES = ["direct", "topic", "fanout", "headers"];
const USER_TAGS = ["administrator", "monitoring", "policymaker", "management", "impersonator"];

// 消息属性中在详情元信息里展示的标量字段（headers 单独成表）
const MSG_SCALAR_PROPS: { key: string; label: string; format?: (v: unknown) => string }[] = [
  { key: "content_type", label: "类型" },
  { key: "content_encoding", label: "编码" },
  {
    key: "delivery_mode",
    label: "持久化",
    format: (v) => (Number(v) === 2 ? "持久化" : Number(v) === 1 ? "非持久化" : str(v)),
  },
  { key: "priority", label: "优先级" },
  { key: "correlation_id", label: "关联 ID" },
  { key: "reply_to", label: "回复队列" },
  { key: "expiration", label: "过期" },
  { key: "message_id", label: "消息 ID" },
  { key: "timestamp", label: "时间戳" },
  { key: "type", label: "类型标识" },
  { key: "user_id", label: "用户 ID" },
  { key: "app_id", label: "应用 ID" },
];

export default function RabbitMQPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  // 早退下沉到 hooks 之后后，此处不再有 TS 窄化；hook/函数区统一用非空别名，行为与原先 connId || "" 一致
  const cid = connId ?? "";
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === cid));

  const [overview, setOverview] = useState<Record<string, unknown>>({});
  const [connections, setConnections] = useState<Row[]>([]);
  const [channels, setChannels] = useState<Row[]>([]);
  const [vhosts, setVhosts] = useState<Row[]>([]);
  const [exchanges, setExchanges] = useState<Row[]>([]);
  const [queues, setQueues] = useState<Row[]>([]);
  const [bindings, setBindings] = useState<Row[]>([]);
  const [users, setUsers] = useState<Row[]>([]);
  const [permissions, setPermissions] = useState<Row[]>([]);
  const [policies, setPolicies] = useState<Row[]>([]);
  const [parameters, setParameters] = useState<Row[]>([]);
  const [globalParameters, setGlobalParameters] = useState<Row[]>([]);
  const [topicPerms, setTopicPerms] = useState<Row[]>([]);
  const [opPolicies, setOpPolicies] = useState<Row[]>([]);
  const [userLimits, setUserLimits] = useState<Row[]>([]);
  const [vhostLimits, setVhostLimits] = useState<Row[]>([]);

  const [vhostFilter, setVhostFilter] = useState("");
  const [tab, setTab] = useState("overview");
  const [loading, setLoading] = useState(false);
  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);

  // 由当前叶子页签反推所属分组；程序化跳转（如队列→发布）时分组自动跟随
  const activeGroup = TAB_GROUPS.find((g) => g.tabs.includes(tab)) ?? TAB_GROUPS[0];
  const switchGroup = (key: string) => {
    const g = TAB_GROUPS.find((x) => x.key === key) ?? TAB_GROUPS[0];
    setTab(g.tabs[0]);
  };

  const [detail, setDetail] = useState<{ title: string; rows: [string, React.ReactNode][] } | null>(null);

  // 新建交换机 / 队列 / 绑定弹窗
  const [exOpen, setExOpen] = useState(false);
  const [qOpen, setQOpen] = useState(false);
  const [bindOpen, setBindOpen] = useState(false);

  // 表单 / 消息浏览 / 发布状态（hooks 必须在提前 return 之前声明）
  const [exForm, setExForm] = useState({ name: "", type: "direct", durable: true, autoDelete: false, internal: false, args: "" });
  const [qForm, setQForm] = useState({ name: "", durable: true, autoDelete: false, exclusive: false, args: "" });
  const [bindForm, setBindForm] = useState({ source: "", destType: "q" as "q" | "e", destination: "", routingKey: "", args: "" });
  const [msgQueue, setMsgQueue] = useState("");
  const [msgAckmode, setMsgAckmode] = useState("ack_requeue_true");
  const [msgCount, setMsgCount] = useState(10);
  const [msgList, setMsgList] = useState<Row[]>([]);
  const [msgLoading, setMsgLoading] = useState(false);
  const [detailMsg, setDetailMsg] = useState<Row | null>(null);
  const [msgHex, setMsgHex] = useState(false);
  const [msgFilter, setMsgFilter] = useState("");
  // 顺序 / 分页：仅作用于已拉取的本批（RabbitMQ 队列无 offset 位点，不做服务端翻页）
  const [msgOrder, setMsgOrder] = useState<"asc" | "desc">("asc");
  const [msgPage, setMsgPage] = useState(1);
  const [msgPageSize, setMsgPageSize] = useState(10);
  // 重新发布（把当前消息投到指定交换机 / 路由键）
  const [fwdOpen, setFwdOpen] = useState(false);
  const [fwdExchange, setFwdExchange] = useState("");
  const [fwdRouting, setFwdRouting] = useState("");
  const [fwdPayload, setFwdPayload] = useState("");
  const [fwdHeaders, setFwdHeaders] = useState("");
  const [pubExchange, setPubExchange] = useState("");
  const [pubRouting, setPubRouting] = useState("");
  const [pubPayload, setPubPayload] = useState("");
  const [pubHeaders, setPubHeaders] = useState("");
  const [pubAdvOpen, setPubAdvOpen] = useState(false);

  // 批量投递 / 循环发送：后台任务在后端，进度靠轮询；循环定时器在前端，关页即停
  const [pubCount, setPubCount] = useState(1);
  const [pubRate, setPubRate] = useState(0);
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

  // administrator 弹窗状态
  const [vhostOpen, setVhostOpen] = useState(false);
  const [userOpen, setUserOpen] = useState(false);
  const [permOpen, setPermOpen] = useState(false);
  const [policyOpen, setPolicyOpen] = useState(false);
  const [paramOpen, setParamOpen] = useState(false);
  const [globalParamOpen, setGlobalParamOpen] = useState(false);
  const [vhostForm, setVhostForm] = useState({ name: "", description: "", tags: "", tracing: false });
  const [userForm, setUserForm] = useState({ name: "", password: "", tags: [] as string[] });
  const [permForm, setPermForm] = useState({ vhost: "", user: "", configure: ".*", write: ".*", read: ".*" });
  const [policyForm, setPolicyForm] = useState({ vhost: "", name: "", pattern: "", applyTo: "queues", priority: 0, definition: "" });
  const [paramForm, setParamForm] = useState({ component: "", vhost: "", name: "", value: "" });
  const [globalParamForm, setGlobalParamForm] = useState({ name: "", value: "" });

  // 次级管理对象：主题权限 / 运维策略 / 用户限额
  const [topicPermOpen, setTopicPermOpen] = useState(false);
  const [opPolicyOpen, setOpPolicyOpen] = useState(false);
  const [userLimitOpen, setUserLimitOpen] = useState(false);
  const [topicPermForm, setTopicPermForm] = useState({ vhost: "", user: "", exchange: "", write: ".*", read: ".*" });
  const [opPolicyForm, setOpPolicyForm] = useState({ vhost: "", name: "", pattern: "", applyTo: "queues", priority: 0, definition: "" });
  const [userLimitForm, setUserLimitForm] = useState({ user: "", type: "max-connections", value: 100 });
  const [vhostLimitOpen, setVhostLimitOpen] = useState(false);
  const [vhostLimitForm, setVhostLimitForm] = useState({ vhost: "", type: "max-connections", value: 100 });

  const defaultVhost = (conn?.database ?? "").trim();

  const loadAll = useCallback(async () => {
    if (!cid) return;
    setOffline(false);
    setLoading(true);
    try {
      const [ov, conns, chans, vhs, exs, qs, bds, usrs, perms, pols, prms, gprms, tps, ops, uls, vls] = await Promise.all([
        rmq.overview(cid),
        rmq.connections(cid),
        rmq.channels(cid),
        rmq.vhosts(cid),
        rmq.exchanges(cid),
        rmq.queues(cid),
        rmq.bindings(cid),
        rmq.users(cid),
        rmq.permissions(cid),
        rmq.policies(cid),
        rmq.parameters(cid),
        rmq.globalParameters(cid),
        rmq.topicPermissions(cid),
        rmq.operatorPolicies(cid),
        rmq.userLimits(cid),
        rmq.vhostLimits(cid),
      ]);
      setOverview(ov);
      setConnections(conns);
      setChannels(chans);
      setVhosts(vhs);
      setExchanges(exs);
      setQueues(qs);
      setBindings(bds);
      setUsers(usrs);
      setPermissions(perms);
      setPolicies(pols);
      setParameters(prms);
      setGlobalParameters(gprms);
      setTopicPerms(tps);
      setOpPolicies(ops);
      setUserLimits(uls);
      setVhostLimits(vls);
    } catch (e) {
      if (isOfflineError(e)) setOffline(true);
      else toastError("加载 RabbitMQ 数据失败", e);
    } finally {
      setLoading(false);
    }
  }, [cid]);

  useEffect(() => {
    loadAll();
  }, [loadAll]);

  // 默认落到连接配置里的 vhost；留空表示查看全部 vhost
  useEffect(() => {
    setVhostFilter(defaultVhost);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cid]);

  // 页面卸载时停掉前端循环并中止等待（只关闭前端 SSE/定时器，后端正在跑的那一轮仍会自然结束）
  useEffect(() => {
    return () => {
      const t = loopToken.current;
      if (!t) return;
      t.unmounted = true;
      t.stop = true;
      t.ac.abort();
    };
     
  }, []);

  // 批量任务运行中经 SSE 推送进度；断线自动重连，终态后流自动关闭
  useEffect(() => {
    if (!cid || !batchJob || batchJob.status !== "running") return;
    const close = openBatchStream("rabbitmq", cid, batchJob.id, setBatchJob, {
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
  }, [cid, batchJob?.id, batchJob?.status]);

  const vhostOptions = useMemo(() => {
    const set = new Set<string>();
    if (defaultVhost) set.add(defaultVhost);
    vhosts.forEach((v) => {
      const name = rowStr(v, "name");
      if (name) set.add(name);
    });
    connections.concat(exchanges, queues, bindings).forEach((r) => {
      const name = rowStr(r, "vhost");
      if (name) set.add(name);
    });
    return [...set].sort();
  }, [vhosts, connections, exchanges, queues, bindings, defaultVhost]);

  const matchVhost = (r: Row) => !vhostFilter || rowStr(r, "vhost") === vhostFilter;
  const scoped = (rows: Row[]) => rows.filter(matchVhost);

  // ---------- 概览统计 ----------

  const totals = (overview.object_totals ?? {}) as Record<string, unknown>;
  const queueTotals = (overview.queue_totals ?? {}) as Record<string, unknown>;
  const msgStats = (overview.message_stats ?? {}) as Record<string, unknown>;
  const rateOf = (key: string) => {
    const d = (msgStats[`${key}_details`] ?? {}) as Record<string, unknown>;
    return num(d.rate);
  };

  const overviewStats = [
    { label: "连接", value: fmtNum(totals.connections), hint: `${fmtNum(totals.channels)} 通道` },
    { label: "消费者", value: fmtNum(totals.consumers) },
    { label: "交换机", value: fmtNum(totals.exchanges) },
    { label: "队列", value: fmtNum(totals.queues) },
    { label: "就绪消息", value: fmtNum(queueTotals.messages_ready) },
    { label: "未确认消息", value: fmtNum(queueTotals.messages_unacknowledged) },
    { label: "消息总数", value: fmtNum(queueTotals.messages) },
    { label: "发布速率", value: `${rateOf("publish").toFixed(1)}/s` },
  ];

  const nodeRows: [string, React.ReactNode][] = [
    ["集群名", rowStr(overview, "cluster_name") || "—"],
    ["节点", rowStr(overview, "node") || "—"],
    ["RabbitMQ 版本", rowStr(overview, "rabbitmq_version") || "—"],
    ["Erlang 版本", rowStr(overview, "erlang_version") || "—"],
    ["已发布", fmtNum(msgStats.publish)],
    ["已投递", fmtNum(msgStats.deliver)],
    ["已确认", fmtNum(msgStats.ack)],
  ];

  // ---------- 交换机操作 ----------

  const openCreateExchange = () => {
    setExForm({ name: "", type: "direct", durable: true, autoDelete: false, internal: false, args: "" });
    setExOpen(true);
  };
  const submitCreateExchange = async () => {
    if (!exForm.name.trim()) {
      message.warning("请填写交换机名");
      return;
    }
    let args: Record<string, unknown> = {};
    try {
      args = parseArgs(exForm.args);
    } catch (e) {
      toastError(e);
      return;
    }
    try {
      await rmq.createExchange(cid, {
        vhost: vhostFilter,
        name: exForm.name.trim(),
        type: exForm.type,
        durable: exForm.durable,
        autoDelete: exForm.autoDelete,
        internal: exForm.internal,
        arguments: args,
      });
      message.success("交换机已创建");
      setExOpen(false);
      loadAll();
    } catch (e) {
      toastError("创建交换机失败", e);
    }
  };
  const deleteExchange = async (r: Row) => {
    try {
      await rmq.deleteExchange(cid, rowStr(r, "vhost"), rowStr(r, "name"), true);
      message.success("交换机已删除");
      loadAll();
    } catch (e) {
      toastError("删除交换机失败", e);
    }
  };

  // ---------- 队列操作 ----------

  const openCreateQueue = () => {
    setQForm({ name: "", durable: true, autoDelete: false, exclusive: false, args: "" });
    setQOpen(true);
  };
  const submitCreateQueue = async () => {
    if (!qForm.name.trim()) {
      message.warning("请填写队列名");
      return;
    }
    let args: Record<string, unknown> = {};
    try {
      args = parseArgs(qForm.args);
    } catch (e) {
      toastError(e);
      return;
    }
    try {
      await rmq.createQueue(cid, {
        vhost: vhostFilter,
        name: qForm.name.trim(),
        durable: qForm.durable,
        autoDelete: qForm.autoDelete,
        exclusive: qForm.exclusive,
        arguments: args,
      });
      message.success("队列已创建");
      setQOpen(false);
      loadAll();
    } catch (e) {
      toastError("创建队列失败", e);
    }
  };
  const deleteQueue = async (r: Row) => {
    try {
      await rmq.deleteQueue(cid, rowStr(r, "vhost"), rowStr(r, "name"), true, true);
      message.success("队列已删除");
      loadAll();
    } catch (e) {
      toastError("删除队列失败", e);
    }
  };
  const purgeQueue = async (r: Row) => {
    try {
      await rmq.purgeQueue(cid, rowStr(r, "vhost"), rowStr(r, "name"));
      message.success("队列已清空");
      loadAll();
    } catch (e) {
      toastError("清空队列失败", e);
    }
  };

  // ---------- 绑定操作 ----------

  const openCreateBinding = () => {
    setBindForm({ source: "", destType: "q", destination: "", routingKey: "", args: "" });
    setBindOpen(true);
  };
  const bindDestOptions = useMemo(() => {
    const rows = bindForm.destType === "e" ? scoped(exchanges) : scoped(queues);
    return rows.map((r) => rowStr(r, "name")).filter(Boolean);
  }, [bindForm.destType, exchanges, queues, vhostFilter]);

  const submitCreateBinding = async () => {
    if (!bindForm.source.trim() || !bindForm.destination.trim()) {
      message.warning("请选择源交换机与目标");
      return;
    }
    let args: Record<string, unknown> = {};
    try {
      args = parseArgs(bindForm.args);
    } catch (e) {
      toastError(e);
      return;
    }
    try {
      await rmq.createBinding(cid, {
        vhost: vhostFilter,
        source: bindForm.source.trim(),
        destType: bindForm.destType,
        destination: bindForm.destination.trim(),
        routingKey: bindForm.routingKey.trim(),
        arguments: args,
      });
      message.success("绑定已创建");
      setBindOpen(false);
      loadAll();
    } catch (e) {
      toastError("创建绑定失败", e);
    }
  };
  const deleteBinding = async (r: Row) => {
    try {
      await rmq.deleteBinding(
        cid,
        rowStr(r, "vhost"),
        rowStr(r, "source"),
        rowStr(r, "destination_type") || "q",
        rowStr(r, "destination"),
        rowStr(r, "properties_key")
      );
      message.success("绑定已删除");
      loadAll();
    } catch (e) {
      toastError("删除绑定失败", e);
    }
  };

  // ---------- 连接 / 通道 ----------

  const closeConnection = async (r: Row) => {
    try {
      await rmq.closeConnection(cid, rowStr(r, "name"));
      message.success("连接已关闭");
      loadAll();
    } catch (e) {
      toastError("关闭连接失败", e);
    }
  };
  const closeChannel = async (r: Row) => {
    try {
      await rmq.closeChannel(cid, rowStr(r, "name"));
      message.success("通道已关闭");
      loadAll();
    } catch (e) {
      toastError("关闭通道失败", e);
    }
  };

  const showConnectionDetail = (r: Row) => {
    const props = (r.client_properties ?? {}) as Record<string, unknown>;
    setDetail({
      title: rowStr(r, "name"),
      rows: [
        ["VHost", rowStr(r, "vhost")],
        ["用户", rowStr(r, "user")],
        ["状态", rowStr(r, "state")],
        ["协议", rowStr(r, "protocol")],
        ["客户端", `${rowStr(r, "peer_host")}:${rowStr(r, "peer_port")}`],
        ["服务端", `${rowStr(r, "host")}:${rowStr(r, "port")}`],
        ["通道数", fmtNum(r.channels)],
        ["客户端属性", <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">{prettyJson(props)}</pre>],
        ["消息统计", <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">{prettyJson(r.message_stats)}</pre>],
      ],
    });
  };

  const showChannelDetail = (r: Row) => {
    setDetail({
      title: rowStr(r, "name"),
      rows: [
        ["VHost", rowStr(r, "vhost")],
        ["所属连接", rowStr(r, "connection")],
        ["状态", rowStr(r, "state")],
        ["消费者数", fmtNum(r.consumer_count)],
        ["未确认消息", fmtNum(r.messages_unacknowledged)],
        ["预取上限", fmtNum(r.messages_prefetch)],
        ["确认模式", rowStr(r, "confirm_mode") ? "publisher confirm" : "关闭"],
        ["事务模式", rowStr(r, "transactional") ? "开启" : "关闭"],
        ["消息统计", <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">{prettyJson(r.message_stats)}</pre>],
      ],
    });
  };

  // ---------- 消息浏览 ----------

  const queueOptions = useMemo(
    () => scoped(queues).map((r) => rowStr(r, "name")).filter(Boolean),
    [queues, vhostFilter]
  );

  const browseMessages = async () => {
    if (!msgQueue) {
      message.warning("请选择队列");
      return;
    }
    setMsgLoading(true);
    try {
      const list = await rmq.getMessages(cid, vhostFilter, msgQueue, msgAckmode, msgCount);
      setMsgList(list);
      setMsgOrder("asc");
      setMsgPage(1);
      setDetailMsg(null);
    } catch (e) {
      toastError("获取消息失败", e);
    } finally {
      setMsgLoading(false);
    }
  };

  const msgHeadersOf = (m: Row): Record<string, unknown> => {
    const props = (m.properties ?? {}) as Record<string, unknown>;
    return (props.headers ?? {}) as Record<string, unknown>;
  };

  // 详情元信息中的标量属性（headers 之外、且非空的字段）
  const msgScalarEntries = (m: Row): [string, string][] => {
    const props = (m.properties ?? {}) as Record<string, unknown>;
    const out: [string, string][] = [];
    for (const p of MSG_SCALAR_PROPS) {
      const v = props[p.key];
      if (v == null || v === "") continue;
      out.push([p.label, p.format ? p.format(v) : str(v)]);
    }
    return out;
  };

  // Headers 键值对（对象/数组属性转 JSON 展示）
  const msgHeaderEntries = (m: Row): [string, string][] => {
    return Object.entries(msgHeadersOf(m)).map(([k, v]) => [
      k,
      v == null ? "—" : typeof v === "object" ? prettyJson(v) : str(v),
    ]);
  };

  // 当前选中消息的详情条目（随 detailMsg 派生）
  const detailScalarEntries = useMemo(
    () => (detailMsg ? msgScalarEntries(detailMsg) : []),
     
    [detailMsg]
  );
  const detailHeaderEntries = useMemo(
    () => (detailMsg ? msgHeaderEntries(detailMsg) : []),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [detailMsg]
  );

  // 本批前端过滤：匹配交换机 / 路由键 / 队列 / 载荷 / 属性
  const visibleMessages = useMemo(() => {
    const q = msgFilter.trim().toLowerCase();
    if (!q) return msgList;
    return msgList.filter((m) => {
      const hay = [
        rowStr(m, "exchange"),
        rowStr(m, "routing_key"),
        rowStr(m, "queue"),
        str(m.payload),
        prettyJson(m.properties),
      ]
        .join("\n")
        .toLowerCase();
      return hay.includes(q);
    });
  }, [msgList, msgFilter]);

  // 顺序：倒序仅反转本批展示顺序（RabbitMQ 队列无 offset 位点，不做服务端翻页）
  const orderedMessages = useMemo(() => {
    const arr = [...visibleMessages];
    return msgOrder === "desc" ? arr.reverse() : arr;
  }, [visibleMessages, msgOrder]);

  const msgPageCount = Math.max(1, Math.ceil(orderedMessages.length / msgPageSize));
  const safeMsgPage = Math.min(msgPage, msgPageCount);
  const pagedMessages = useMemo(
    () => orderedMessages.slice((safeMsgPage - 1) * msgPageSize, safeMsgPage * msgPageSize),
    [orderedMessages, safeMsgPage, msgPageSize]
  );

  const switchMsgOrder = (o: "asc" | "desc") => {
    setMsgOrder(o);
    setMsgPage(1);
  };

  const copyText = (txt: string, label: string) => {
    if (txt == null) {
      message.warning(`该消息没有${label}`);
      return;
    }
    navigator.clipboard
      ?.writeText(txt)
      .then(() => message.success(`已复制${label}`))
      .catch(() => message.warning("复制失败"));
  };

  const openForward = (m: Row) => {
    setDetailMsg(m);
    setFwdExchange(rowStr(m, "exchange"));
    setFwdRouting(rowStr(m, "routing_key"));
    setFwdPayload(str(m.payload));
    const headers = msgHeadersOf(m);
    setFwdHeaders(Object.keys(headers).length ? prettyJson(headers) : "");
    setFwdOpen(true);
  };

  const submitForward = async () => {
    if (!detailMsg) return;
    if (!fwdPayload.trim()) {
      message.warning("消息内容为空");
      return;
    }
    let headers: Record<string, unknown> = {};
    try {
      headers = parseArgs(fwdHeaders);
    } catch (e) {
      toastError(e);
      return;
    }
    const props = { ...((detailMsg.properties ?? {}) as Record<string, unknown>), headers };
    try {
      await rmq.publish(cid, vhostFilter, fwdExchange.trim(), fwdRouting.trim(), fwdPayload, props);
      message.success("消息已转发");
      setFwdOpen(false);
    } catch (e) {
      toastError("转发失败", e);
    }
  };

  // ---------- 发布消息 ----------

  const exchangeOptions = useMemo(
    () => scoped(exchanges).map((r) => rowStr(r, "name")).filter(Boolean),
    [exchanges, vhostFilter]
  );

  // 空态/离线态放在全部 hook 之后：conn 从 undefined 变可用时 hook 数量不能变，
  // 否则 React 抛 #310（Rendered more hooks than during the previous render）整页白屏。
  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  if (offline) {
    return (
      <div className="flex h-full flex-col">
        <ConnBar conn={conn} />
        <ConnOffline onRetry={loadAll} />
      </div>
    );
  }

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

  const parsePubHeaders = (): Record<string, unknown> => {
    if (!pubHeaders.trim()) return {};
    return parseArgs(pubHeaders);
  };

  const buildBatchReq = (count: number) => ({
    vhost: vhostFilter,
    exchange: pubExchange.trim(),
    routingKey: pubRouting.trim(),
    payload: pubPayload,
    properties: { headers: parsePubHeaders() },
    count,
    rate: pubRate,
  });

  const publish = async () => {
    if (!pubPayload.trim()) {
      message.warning("请填写消息内容");
      return;
    }
    let headers: Record<string, unknown> = {};
    try {
      headers = parsePubHeaders();
    } catch (e) {
      toastError(e);
      return;
    }
    try {
      await rmq.publish(connId, vhostFilter, pubExchange.trim(), pubRouting.trim(), pubPayload, { headers });
      message.success("消息已发布");
      setPubPayload("");
    } catch (e) {
      toastError("发布失败", e);
    }
  };

  // 启动一个后台批量投递任务，返回任务快照；失败返回 null。
  const runBatch = async (): Promise<BatchJob | null> => {
    if (!pubPayload.trim()) {
      message.warning("请填写消息内容");
      return null;
    }
    setBatchStarting(true);
    try {
      const job = await rmq.startBatch(connId, buildBatchReq(pubCount));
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
    if (!pubPayload.trim()) {
      message.warning("请填写消息内容");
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
        await rmq.cancelBatch(connId, jobId);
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
          cur = await rmq.startBatch(connId, buildBatchReq(countThisRound));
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
          cur = await awaitBatchTerminal("rabbitmq", connId, cur.id, setBatchJob, {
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

  const clearPub = () => {
    setPubExchange("");
    setPubRouting("");
    setPubPayload("");
    setPubHeaders("");
    setPubCount(1);
    setPubRate(0);
    setLoopMode(false);
  };

  // ---------- administrator：vhost / 用户 / 权限 / 策略 / 参数 / 定义 ----------

  const parseValue = (text: string): unknown => {
    const t = text.trim();
    if (t === "") return "";
    try {
      return JSON.parse(t);
    } catch {
      return t;
    }
  };

  const openCreateVhost = () => { setVhostForm({ name: "", description: "", tags: "", tracing: false }); setVhostOpen(true); };
  const submitUpsertVhost = async () => {
    if (!vhostForm.name.trim()) {
      message.warning("请填写 vhost 名");
      return;
    }
    try {
      await rmq.upsertVhost(connId, vhostForm);
      message.success("vhost 已保存");
      setVhostOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存 vhost 失败", e);
    }
  };
  const deleteVhost = async (r: Row) => {
    try {
      await rmq.deleteVhost(connId, rowStr(r, "name"));
      message.success("vhost 已删除");
      loadAll();
    } catch (e) {
      toastError("删除 vhost 失败", e);
    }
  };

  const openCreateUser = () => { setUserForm({ name: "", password: "", tags: [] }); setUserOpen(true); };
  const submitUpsertUser = async () => {
    if (!userForm.name.trim()) {
      message.warning("请填写用户名");
      return;
    }
    try {
      await rmq.upsertUser(connId, {
        name: userForm.name.trim(),
        password: userForm.password,
        tags: userForm.tags.join(","),
      });
      message.success("用户已保存");
      setUserOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存用户失败", e);
    }
  };
  const deleteUser = async (r: Row) => {
    try {
      await rmq.deleteUser(connId, rowStr(r, "name"));
      message.success("用户已删除");
      loadAll();
    } catch (e) {
      toastError("删除用户失败", e);
    }
  };

  const openGrantPermission = () => {
    setPermForm({ vhost: vhostFilter, user: "", configure: ".*", write: ".*", read: ".*" });
    setPermOpen(true);
  };
  const submitGrantPermission = async () => {
    if (!permForm.user.trim() || !permForm.vhost.trim()) {
      message.warning("请选择用户与 vhost");
      return;
    }
    try {
      await rmq.grantPermission(connId, permForm);
      message.success("权限已授予");
      setPermOpen(false);
      loadAll();
    } catch (e) {
      toastError("授予权限失败", e);
    }
  };
  const revokePermission = async (r: Row) => {
    try {
      await rmq.revokePermission(connId, rowStr(r, "vhost"), rowStr(r, "user"));
      message.success("权限已撤销");
      loadAll();
    } catch (e) {
      toastError("撤销权限失败", e);
    }
  };

  const openCreatePolicy = () => {
    setPolicyForm({ vhost: vhostFilter, name: "", pattern: "", applyTo: "queues", priority: 0, definition: "" });
    setPolicyOpen(true);
  };
  const submitUpsertPolicy = async () => {
    if (!policyForm.name.trim() || !policyForm.vhost.trim() || !policyForm.pattern.trim()) {
      message.warning("vhost、策略名与匹配模式必填");
      return;
    }
    let definition: Record<string, unknown> = {};
    try {
      definition = parseArgs(policyForm.definition);
    } catch (e) {
      toastError(e);
      return;
    }
    try {
      await rmq.upsertPolicy(connId, {
        vhost: policyForm.vhost,
        name: policyForm.name.trim(),
        pattern: policyForm.pattern.trim(),
        applyTo: policyForm.applyTo,
        priority: policyForm.priority,
        definition,
      });
      message.success("策略已保存");
      setPolicyOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存策略失败", e);
    }
  };
  const deletePolicy = async (r: Row) => {
    try {
      await rmq.deletePolicy(connId, rowStr(r, "vhost"), rowStr(r, "name"));
      message.success("策略已删除");
      loadAll();
    } catch (e) {
      toastError("删除策略失败", e);
    }
  };

  const openCreateParameter = () => {
    setParamForm({ component: "", vhost: vhostFilter, name: "", value: "" });
    setParamOpen(true);
  };
  const submitUpsertParameter = async () => {
    if (!paramForm.component.trim() || !paramForm.vhost.trim() || !paramForm.name.trim()) {
      message.warning("组件、vhost 与参数名必填");
      return;
    }
    try {
      await rmq.upsertParameter(connId, {
        component: paramForm.component.trim(),
        vhost: paramForm.vhost,
        name: paramForm.name.trim(),
        value: parseValue(paramForm.value),
      });
      message.success("参数已保存");
      setParamOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存参数失败", e);
    }
  };
  const deleteParameter = async (r: Row) => {
    try {
      await rmq.deleteParameter(connId, rowStr(r, "component"), rowStr(r, "vhost"), rowStr(r, "name"));
      message.success("参数已删除");
      loadAll();
    } catch (e) {
      toastError("删除参数失败", e);
    }
  };

  const openCreateGlobalParameter = () => { setGlobalParamForm({ name: "", value: "" }); setGlobalParamOpen(true); };
  const submitUpsertGlobalParameter = async () => {
    if (!globalParamForm.name.trim()) {
      message.warning("请填写参数名");
      return;
    }
    try {
      await rmq.upsertGlobalParameter(connId, {
        name: globalParamForm.name.trim(),
        value: parseValue(globalParamForm.value),
      });
      message.success("全局参数已保存");
      setGlobalParamOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存全局参数失败", e);
    }
  };
  const deleteGlobalParameter = async (r: Row) => {
    try {
      await rmq.deleteGlobalParameter(connId, rowStr(r, "name"));
      message.success("全局参数已删除");
      loadAll();
    } catch (e) {
      toastError("删除全局参数失败", e);
    }
  };

  const exportDefinitions = async () => {
    try {
      const blob = await rmq.exportDefinitions(connId);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = "rabbitmq-definitions.json";
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1500);
    } catch (e) {
      toastError("导出定义失败", e);
    }
  };
  const importDefinitions = (file: File) => {
    const reader = new FileReader();
    reader.onload = () => {
      try {
        const parsed = JSON.parse(String(reader.result));
        rmq.importDefinitions(connId, parsed)
          .then(() => {
            message.success("定义已导入");
            loadAll();
          })
          .catch((e) => toastError("导入定义失败", e));
      } catch (e) {
        toastError("定义文件不是合法 JSON", e);
      }
    };
    reader.readAsText(file);
  };

  // ---------- 次级管理对象：主题权限 / 运维策略 / 用户限额 ----------

  const openCreateTopicPerm = () => {
    setTopicPermForm({ vhost: vhostFilter, user: "", exchange: "", write: ".*", read: ".*" });
    setTopicPermOpen(true);
  };
  const submitUpsertTopicPerm = async () => {
    if (!topicPermForm.user.trim() || !topicPermForm.vhost.trim() || !topicPermForm.exchange.trim()) {
      message.warning("用户、vhost 与交换器必填");
      return;
    }
    try {
      await rmq.upsertTopicPermission(connId, topicPermForm);
      message.success("主题权限已保存");
      setTopicPermOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存主题权限失败", e);
    }
  };
  const deleteTopicPerm = async (r: Row) => {
    try {
      await rmq.deleteTopicPermission(connId, rowStr(r, "vhost"), rowStr(r, "user"));
      message.success("主题权限已撤销");
      loadAll();
    } catch (e) {
      toastError("撤销主题权限失败", e);
    }
  };

  const openCreateOpPolicy = () => {
    setOpPolicyForm({ vhost: vhostFilter, name: "", pattern: "", applyTo: "queues", priority: 0, definition: "" });
    setOpPolicyOpen(true);
  };
  const submitUpsertOpPolicy = async () => {
    if (!opPolicyForm.name.trim() || !opPolicyForm.vhost.trim() || !opPolicyForm.pattern.trim()) {
      message.warning("vhost、策略名与匹配模式必填");
      return;
    }
    let definition: Record<string, unknown> = {};
    try {
      definition = parseArgs(opPolicyForm.definition);
    } catch (e) {
      toastError(e);
      return;
    }
    try {
      await rmq.upsertOperatorPolicy(connId, {
        vhost: opPolicyForm.vhost,
        name: opPolicyForm.name.trim(),
        pattern: opPolicyForm.pattern.trim(),
        applyTo: opPolicyForm.applyTo,
        priority: opPolicyForm.priority,
        definition,
      });
      message.success("运维策略已保存");
      setOpPolicyOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存运维策略失败", e);
    }
  };
  const deleteOpPolicy = async (r: Row) => {
    try {
      await rmq.deleteOperatorPolicy(connId, rowStr(r, "vhost"), rowStr(r, "name"));
      message.success("运维策略已删除");
      loadAll();
    } catch (e) {
      toastError("删除运维策略失败", e);
    }
  };

  const openCreateUserLimit = () => {
    setUserLimitForm({ user: "", type: "max-connections", value: 100 });
    setUserLimitOpen(true);
  };
  const submitUpsertUserLimit = async () => {
    if (!userLimitForm.user.trim()) {
      message.warning("请选择用户");
      return;
    }
    try {
      await rmq.upsertUserLimit(connId, userLimitForm);
      message.success("用户限额已保存");
      setUserLimitOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存用户限额失败", e);
    }
  };
  const deleteUserLimit = async (r: Row, limitType: string) => {
    try {
      await rmq.deleteUserLimit(connId, rowStr(r, "user"), limitType);
      message.success("用户限额已删除");
      loadAll();
    } catch (e) {
      toastError("删除用户限额失败", e);
    }
  };

  const openCreateVhostLimit = () => {
    setVhostLimitForm({ vhost: vhostFilter, type: "max-connections", value: 100 });
    setVhostLimitOpen(true);
  };
  const submitUpsertVhostLimit = async () => {
    if (!vhostLimitForm.vhost.trim()) {
      message.warning("请选择 vhost");
      return;
    }
    try {
      await rmq.upsertVhostLimit(connId, vhostLimitForm);
      message.success("vhost 限额已保存");
      setVhostLimitOpen(false);
      loadAll();
    } catch (e) {
      toastError("保存 vhost 限额失败", e);
    }
  };
  const deleteVhostLimit = async (r: Row, limitType: string) => {
    try {
      await rmq.deleteVhostLimit(connId, rowStr(r, "vhost"), limitType);
      message.success("vhost 限额已删除");
      loadAll();
    } catch (e) {
      toastError("删除 vhost 限额失败", e);
    }
  };

  // 限额行内取值：value 为 { "max-connections": n, "max-channels": n, "max-queues": n }
  const limitVal = (r: Row, key: string): number => {
    const v = (r.value ?? {}) as Record<string, unknown>;
    return v[key] === undefined || v[key] === null ? 0 : num(v[key]);
  };

  // ---------- 表格列 ----------

  const exchangeColumns = [
    {
      title: "名称",
      dataIndex: "name",
      render: (v: string, r: Row) => (
        <button className="font-mono text-primary-light hover:underline" onClick={() => showExchangeDetail(r)}>
          {v || "(默认交换机)"}
        </button>
      ),
    },
    { title: "VHost", dataIndex: "vhost", width: 120, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "类型", dataIndex: "type", width: 100, render: (v: string) => <Tag>{v}</Tag> },
    { title: "持久化", dataIndex: "durable", width: 80, render: (v: boolean) => <Tag color={v ? "green" : "default"}>{v ? "是" : "否"}</Tag> },
    { title: "自动删除", dataIndex: "auto_delete", width: 90, render: (v: boolean) => <Tag color={v ? "orange" : "default"}>{v ? "是" : "否"}</Tag> },
    { title: "内部", dataIndex: "internal", width: 70, render: (v: boolean) => <Tag color={v ? "purple" : "default"}>{v ? "是" : "否"}</Tag> },
    { title: "参数", dataIndex: "arguments", render: (v: unknown) => <span className="text-xs text-content-muted">{argText(v)}</span> },
    {
      title: "操作",
      width: 110,
      render: (_: unknown, r: Row) => (
        <div className="flex items-center gap-1">
          <Tooltip title="发布消息">
            <Button size="small" type="text" icon={<Send className="h-3.5 w-3.5" />} onClick={() => { setPubExchange(rowStr(r, "name")); setTab("publish"); }} />
          </Tooltip>
          <Popconfirm title="删除该交换机？仅在未被绑定时可删除" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteExchange(r)}>
            <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
          </Popconfirm>
        </div>
      ),
    },
  ];

  const showExchangeDetail = (r: Row) => {
    setDetail({
      title: rowStr(r, "name"),
      rows: [
        ["VHost", rowStr(r, "vhost")],
        ["类型", rowStr(r, "type")],
        ["持久化", rowStr(r, "durable") ? "是" : "否"],
        ["自动删除", rowStr(r, "auto_delete") ? "是" : "否"],
        ["内部", rowStr(r, "internal") ? "是" : "否"],
        ["参数", <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">{prettyJson(r.arguments)}</pre>],
        ["消息统计", <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">{prettyJson(r.message_stats)}</pre>],
      ],
    });
  };

  const queueColumns = [
    {
      title: "名称",
      dataIndex: "name",
      render: (v: string, r: Row) => (
        <button className="font-mono text-primary-light hover:underline" onClick={() => showQueueDetail(r)}>
          {v}
        </button>
      ),
    },
    { title: "VHost", dataIndex: "vhost", width: 120, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "消费者", dataIndex: "consumers", width: 80, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "就绪", dataIndex: "messages_ready", width: 80, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "未确认", dataIndex: "messages_unacknowledged", width: 90, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "消息总数", dataIndex: "messages", width: 90, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "内存", dataIndex: "memory", width: 90, align: "right" as const, render: (v: unknown) => (v ? `${(num(v) / 1024).toFixed(1)} KB` : "—") },
    { title: "状态", dataIndex: "state", width: 90, render: (v: string) => <Tag color={v === "running" ? "green" : "default"}>{v || "—"}</Tag> },
    {
      title: "操作",
      width: 150,
      render: (_: unknown, r: Row) => (
        <div className="flex items-center gap-1">
          <Tooltip title="浏览消息">
            <Button size="small" type="text" icon={<Link2 className="h-3.5 w-3.5" />} onClick={() => { setMsgQueue(rowStr(r, "name")); setTab("messages"); }} />
          </Tooltip>
          <Popconfirm title="清空队列中的所有消息？" okText="清空" okButtonProps={{ danger: true }} onConfirm={() => purgeQueue(r)}>
            <Button size="small" type="text" danger icon={<Eraser className="h-3.5 w-3.5" />} />
          </Popconfirm>
          <Popconfirm title="删除该队列？仅在无消息且无消费者时可删除" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteQueue(r)}>
            <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
          </Popconfirm>
        </div>
      ),
    },
  ];

  const showQueueDetail = (r: Row) => {
    setDetail({
      title: rowStr(r, "name"),
      rows: [
        ["VHost", rowStr(r, "vhost")],
        ["持久化", rowStr(r, "durable") ? "是" : "否"],
        ["自动删除", rowStr(r, "auto_delete") ? "是" : "否"],
        ["独占", rowStr(r, "exclusive") ? "是" : "否"],
        ["消费者", fmtNum(r.consumers)],
        ["就绪消息", fmtNum(r.messages_ready)],
        ["未确认消息", fmtNum(r.messages_unacknowledged)],
        ["消息总数", fmtNum(r.messages)],
        ["参数", <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">{prettyJson(r.arguments)}</pre>],
        ["消息统计", <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">{prettyJson(r.message_stats)}</pre>],
      ],
    });
  };

  const bindingColumns = [
    { title: "源交换机", dataIndex: "source", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "源类型", dataIndex: "source_type", width: 90, render: (v: string) => <Tag>{v}</Tag> },
    { title: "目标", dataIndex: "destination", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "目标类型", dataIndex: "destination_type", width: 100, render: (v: string) => <Tag>{v}</Tag> },
    { title: "路由键", dataIndex: "routing_key", render: (v: string) => <span className="font-mono text-xs">{v || "—"}</span> },
    { title: "参数", dataIndex: "arguments", render: (v: unknown) => <span className="text-xs text-content-muted">{argText(v)}</span> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="删除该绑定？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteBinding(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const connectionColumns = [
    {
      title: "连接",
      dataIndex: "name",
      render: (v: string, r: Row) => (
        <button className="font-mono text-primary-light hover:underline" onClick={() => showConnectionDetail(r)}>
          {v}
        </button>
      ),
    },
    { title: "VHost", dataIndex: "vhost", width: 110, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "用户", dataIndex: "user", width: 100, render: (v: string) => v || "—" },
    { title: "客户端", render: (_: unknown, r: Row) => <span className="font-mono text-xs">{rowStr(r, "peer_host")}:{rowStr(r, "peer_port")}</span> },
    { title: "状态", dataIndex: "state", width: 90, render: (v: string) => <Tag color={v === "running" ? "green" : "default"}>{v}</Tag> },
    { title: "通道", dataIndex: "channels", width: 70, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "协议", dataIndex: "protocol", width: 90, render: (v: string) => v || "—" },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="强制关闭该连接？" okText="关闭" okButtonProps={{ danger: true }} onConfirm={() => closeConnection(r)}>
          <Button size="small" type="text" danger icon={<X className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const channelColumns = [
    {
      title: "通道",
      dataIndex: "name",
      render: (v: string, r: Row) => (
        <button className="font-mono text-primary-light hover:underline" onClick={() => showChannelDetail(r)}>
          {v}
        </button>
      ),
    },
    { title: "VHost", dataIndex: "vhost", width: 110, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "所属连接", dataIndex: "connection", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "状态", dataIndex: "state", width: 90, render: (v: string) => <Tag color={v === "running" ? "green" : "default"}>{v}</Tag> },
    { title: "消费者", dataIndex: "consumer_count", width: 80, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "未确认", dataIndex: "messages_unacknowledged", width: 90, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "预取", dataIndex: "messages_prefetch", width: 70, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="强制关闭该通道？" okText="关闭" okButtonProps={{ danger: true }} onConfirm={() => closeChannel(r)}>
          <Button size="small" type="text" danger icon={<X className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const vhostColumns = [
    {
      title: "名称",
      dataIndex: "name",
      render: (v: string) => <span className="font-mono text-content">{v}</span>,
    },
    { title: "描述", dataIndex: "description", render: (v: string) => v || "—" },
    { title: "标签", dataIndex: "tags", render: (v: string) => v || "—" },
    { title: "消息", dataIndex: "messages", width: 90, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "消费者", dataIndex: "consumers", width: 80, align: "right" as const, render: (v: unknown) => fmtNum(v) },
    { title: "追踪", dataIndex: "tracing", width: 80, render: (v: boolean) => <Tag color={v ? "orange" : "default"}>{v ? "开" : "关"}</Tag> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="删除该 vhost？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteVhost(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const userColumns = [
    { title: "用户名", dataIndex: "name", render: (v: string) => <span className="font-mono text-content">{v}</span> },
    {
      title: "标签",
      dataIndex: "tags",
      render: (v: string) => (v ? v.split(",").map((t) => <Tag key={t}>{t}</Tag>) : <span className="text-content-faint">—</span>),
    },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="删除该用户？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteUser(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const permissionColumns = [
    { title: "用户", dataIndex: "user", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "VHost", dataIndex: "vhost", width: 120, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "配置", dataIndex: "configure", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "写", dataIndex: "write", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "读", dataIndex: "read", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="撤销该用户在此 vhost 的权限？" okText="撤销" okButtonProps={{ danger: true }} onConfirm={() => revokePermission(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const policyColumns = [
    { title: "策略名", dataIndex: "name", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "VHost", dataIndex: "vhost", width: 110, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "匹配模式", dataIndex: "pattern", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "作用对象", dataIndex: "apply-to", width: 100, render: (v: string) => <Tag>{v}</Tag> },
    { title: "优先级", dataIndex: "priority", width: 80, align: "right" as const, render: (v: unknown) => num(v) },
    { title: "定义", dataIndex: "definition", render: (v: unknown) => <span className="text-xs text-content-muted">{argText(v)}</span> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="删除该策略？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deletePolicy(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const parameterColumns = [
    { title: "组件", dataIndex: "component", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "VHost", dataIndex: "vhost", width: 110, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "参数名", dataIndex: "name", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "值", dataIndex: "value", render: (v: unknown) => <span className="text-xs text-content-muted">{prettyJson(v)}</span> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="删除该参数？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteParameter(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const globalParameterColumns = [
    { title: "参数名", dataIndex: "name", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "值", dataIndex: "value", render: (v: unknown) => <span className="text-xs text-content-muted">{prettyJson(v)}</span> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="删除该全局参数？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteGlobalParameter(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const topicPermColumns = [
    { title: "用户", dataIndex: "user", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "VHost", dataIndex: "vhost", width: 120, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "交换器", dataIndex: "exchange", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "写", dataIndex: "write", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "读", dataIndex: "read", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="撤销该主题权限？" okText="撤销" okButtonProps={{ danger: true }} onConfirm={() => deleteTopicPerm(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const opPolicyColumns = [
    { title: "策略名", dataIndex: "name", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "VHost", dataIndex: "vhost", width: 110, render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "匹配模式", dataIndex: "pattern", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    { title: "作用对象", dataIndex: "apply-to", width: 100, render: (v: string) => <Tag>{v}</Tag> },
    { title: "优先级", dataIndex: "priority", width: 80, align: "right" as const, render: (v: unknown) => num(v) },
    { title: "定义", dataIndex: "definition", render: (v: unknown) => <span className="text-xs text-content-muted">{argText(v)}</span> },
    {
      title: "操作",
      width: 80,
      render: (_: unknown, r: Row) => (
        <Popconfirm title="删除该运维策略？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteOpPolicy(r)}>
          <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
        </Popconfirm>
      ),
    },
  ];

  const userLimitColumns = [
    { title: "用户", dataIndex: "user", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    {
      title: "最大连接数",
      dataIndex: "value",
      width: 120,
      align: "right" as const,
      render: (_: unknown, r: Row) => (limitVal(r, "max-connections") > 0 ? fmtNum(limitVal(r, "max-connections")) : <span className="text-content-faint">—</span>),
    },
    {
      title: "最大通道数",
      dataIndex: "value",
      width: 120,
      align: "right" as const,
      render: (_: unknown, r: Row) => (limitVal(r, "max-channels") > 0 ? fmtNum(limitVal(r, "max-channels")) : <span className="text-content-faint">—</span>),
    },
    {
      title: "操作",
      width: 150,
      render: (_: unknown, r: Row) => (
        <div className="flex items-center gap-1">
          {limitVal(r, "max-connections") > 0 && (
            <Popconfirm title="删除连接数限额？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteUserLimit(r, "max-connections")}>
              <Tooltip title="删除连接数限额">
                <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
              </Tooltip>
            </Popconfirm>
          )}
          {limitVal(r, "max-channels") > 0 && (
            <Popconfirm title="删除通道数限额？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteUserLimit(r, "max-channels")}>
              <Tooltip title="删除通道数限额">
                <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
              </Tooltip>
            </Popconfirm>
          )}
        </div>
      ),
    },
  ];

  const vhostLimitColumns = [
    { title: "VHost", dataIndex: "vhost", render: (v: string) => <span className="font-mono text-xs">{v}</span> },
    {
      title: "最大连接数",
      dataIndex: "value",
      width: 120,
      align: "right" as const,
      render: (_: unknown, r: Row) => (limitVal(r, "max-connections") > 0 ? fmtNum(limitVal(r, "max-connections")) : <span className="text-content-faint">—</span>),
    },
    {
      title: "最大队列数",
      dataIndex: "value",
      width: 120,
      align: "right" as const,
      render: (_: unknown, r: Row) => (limitVal(r, "max-queues") > 0 ? fmtNum(limitVal(r, "max-queues")) : <span className="text-content-faint">—</span>),
    },
    {
      title: "操作",
      width: 150,
      render: (_: unknown, r: Row) => (
        <div className="flex items-center gap-1">
          {limitVal(r, "max-connections") > 0 && (
            <Popconfirm title="删除连接数限额？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteVhostLimit(r, "max-connections")}>
              <Tooltip title="删除连接数限额">
                <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
              </Tooltip>
            </Popconfirm>
          )}
          {limitVal(r, "max-queues") > 0 && (
            <Popconfirm title="删除队列数限额？" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => deleteVhostLimit(r, "max-queues")}>
              <Tooltip title="删除队列数限额">
                <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
              </Tooltip>
            </Popconfirm>
          )}
        </div>
      ),
    },
  ];

  const tabItems = [
    {
      key: "overview",
      label: "概览",
      children: (
        <div className="space-y-4">
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            {overviewStats.map((s) => (
              <StatTile key={s.label} label={s.label} value={s.value} hint={s.hint} />
            ))}
          </div>
          <div className="omni-panel p-4">
            <div className="mb-3 text-sm font-medium text-content">节点信息</div>
            <div className="grid grid-cols-1 gap-x-6 gap-y-2 sm:grid-cols-2 lg:grid-cols-3">
              {nodeRows.map(([k, v]) => (
                <div key={k} className="flex items-start gap-2 text-xs">
                  <span className="w-24 shrink-0 text-content-muted">{k}</span>
                  <span className="min-w-0 flex-1 break-all font-mono text-content">{v}</span>
                </div>
              ))}
            </div>
          </div>
        </div>
      ),
    },
    {
      key: "connections",
      label: `连接（${scoped(connections).length}）`,
      children: (
        <Table size="small" rowKey={(r) => rowStr(r, "name")} dataSource={scoped(connections)} pagination={false} scroll={{ x: "max-content" }} columns={connectionColumns as never} />
      ),
    },
    {
      key: "channels",
      label: `通道（${scoped(channels).length}）`,
      children: (
        <Table size="small" rowKey={(r) => rowStr(r, "name")} dataSource={scoped(channels)} pagination={false} scroll={{ x: "max-content" }} columns={channelColumns as never} />
      ),
    },
    {
      key: "exchanges",
      label: `交换机（${scoped(exchanges).length}）`,
      children: (
        <Table size="small" rowKey={(r) => `${rowStr(r, "vhost")}/${rowStr(r, "name")}`} dataSource={scoped(exchanges)} pagination={false} scroll={{ x: "max-content" }} columns={exchangeColumns as never} />
      ),
    },
    {
      key: "queues",
      label: `队列（${scoped(queues).length}）`,
      children: (
        <Table size="small" rowKey={(r) => `${rowStr(r, "vhost")}/${rowStr(r, "name")}`} dataSource={scoped(queues)} pagination={false} scroll={{ x: "max-content" }} columns={queueColumns as never} />
      ),
    },
    {
      key: "bindings",
      label: `绑定（${scoped(bindings).length}）`,
      children: (
        <Table size="small" rowKey={(r) => `${rowStr(r, "source")}|${rowStr(r, "destination")}|${rowStr(r, "properties_key")}`} dataSource={scoped(bindings)} pagination={false} scroll={{ x: "max-content" }} columns={bindingColumns as never} />
      ),
    },
    {
      key: "messages",
      label: "消息浏览",
      children: (
        <div className="flex min-h-0 flex-1 flex-col gap-3">
          {/* 工具栏：队列 / 确认模式 / 条数 / 刷新 / Hex / 本批过滤 */}
          <div className="flex flex-wrap items-center gap-2">
            <Select
              value={msgQueue}
              onChange={setMsgQueue}
              placeholder="选择队列"
              style={{ width: 220 }}
              showSearch
              options={queueOptions.map((q) => ({ label: q, value: q }))}
            />
            <Select
              value={msgAckmode}
              onChange={setMsgAckmode}
              style={{ width: 180 }}
              options={[
                { label: "预览后回队（不删除）", value: "ack_requeue_true" },
                { label: "取出即删除", value: "ack_requeue_false" },
              ]}
            />
            <InputNumber min={1} max={500} value={msgCount} onChange={(v) => setMsgCount(v ?? 10)} style={{ width: 110 }} />
            <Button type="primary" icon={<RefreshCw className="h-3.5 w-3.5" />} loading={msgLoading} onClick={browseMessages}>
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
          {msgFilter && (
            <div className="text-[11px] text-content-faint">
              当前批次 {msgList.length} 条，命中 {visibleMessages.length} 条（过滤只作用于本批）
            </div>
          )}

          <div className="relative flex min-h-0 flex-1 gap-3">
            <div className="flex min-w-0 flex-1 flex-col">
              <div className="min-h-0 flex-1 overflow-auto">
              <table className="w-full border-collapse text-xs">
                <thead className="sticky top-0 z-10 bg-surface-panel">
                  <tr className="text-content-faint">
                    <th className="border-b border-line px-2 py-1.5 text-left font-normal">交换机</th>
                    <th className="border-b border-line px-2 py-1.5 text-left font-normal">路由键</th>
                    <th className="border-b border-line px-2 py-1.5 text-center font-normal">重投</th>
                    <th className="border-b border-line px-2 py-1.5 text-left font-normal">Payload</th>
                    <th className="border-b border-line px-2 py-1.5 text-right font-normal">大小</th>
                    <th className="sticky right-0 w-[76px] whitespace-nowrap border-b border-l border-line bg-surface-panel px-2 py-1.5 text-center font-normal">操作</th>
                  </tr>
                </thead>
                <tbody>
                  {pagedMessages.map((m, idx) => {
                    const sel = detailMsg === m;
                    const payload = str(m.payload);
                    const pretty = prettyPayload(payload).replace(/\s+/g, " ");
                    return (
                      <tr
                        key={idx}
                        onClick={() => setDetailMsg(m)}
                        className={`group cursor-pointer border-b border-line-subtle text-content hover:bg-surface-raised ${
                          sel ? "rmq-msg-row-selected" : ""
                        }`}
                      >
                        <td className="max-w-[160px] truncate px-2 py-1 font-mono" title={rowStr(m, "exchange") || "(默认)"}>
                          {rowStr(m, "exchange") || "(默认)"}
                        </td>
                        <td className="max-w-[160px] truncate px-2 py-1 font-mono text-primary-light" title={rowStr(m, "routing_key") || "—"}>
                          {rowStr(m, "routing_key") || "—"}
                        </td>
                        <td className="px-2 py-1 text-center">
                          {m.redelivered ? <Tag color="orange">redelivered</Tag> : <span className="text-content-faint">—</span>}
                        </td>
                        <td className="max-w-[240px] truncate px-2 py-1 font-mono text-content" title={pretty}>
                          {pretty}
                        </td>
                        <td className="px-2 py-1 text-right font-mono text-content-faint">{payloadSize(payload)} B</td>
                        <td
                          className="sticky right-0 w-[76px] border-l border-line-subtle bg-surface-panel px-2 py-1 text-center shadow-[-10px_0_10px_-10px_rgba(0,0,0,0.5)] group-hover:bg-surface-raised"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <span className="inline-flex items-center justify-center gap-1">
                            <button
                              type="button"
                              onClick={() => copyText(payload, "Payload")}
                              className="cursor-pointer whitespace-nowrap rounded border border-line px-1 py-0.5 text-[11px] hover:border-primary/40 hover:text-primary"
                            >
                              复制
                            </button>
                            <button
                              type="button"
                              onClick={() => openForward(m)}
                              className="cursor-pointer whitespace-nowrap rounded border border-line px-1 py-0.5 text-[11px] hover:border-primary/40 hover:text-primary"
                            >
                              转发
                            </button>
                          </span>
                        </td>
                      </tr>
                    );
                  })}
                  {msgList.length === 0 && (
                    <tr>
                      <td colSpan={6} className="px-3 py-8 text-center text-content-faint">
                        选择队列后获取消息；预览模式下消息不会被移除
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
              {msgList.length > 0 && visibleMessages.length === 0 && (
                <div className="py-6 text-center text-xs text-content-faint">没有命中过滤条件的消息</div>
              )}
              </div>
              {orderedMessages.length > 0 && (
                <div className="mt-2 flex shrink-0 flex-wrap items-center gap-2 border-t border-line bg-surface-panel px-3 py-1.5 text-xs text-content-muted">
                  <span className="shrink-0 whitespace-nowrap tabular-nums">
                    共 {orderedMessages.length} 条 · 第 {safeMsgPage} / {msgPageCount} 页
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
              <aside className="absolute right-0 top-0 h-full w-[360px] overflow-auto border-l border-line bg-surface-panel pl-3 shadow-[-10px_0_16px_-10px_rgba(0,0,0,0.35)]">
                <div className="space-y-3 text-xs">
                  <div className="flex items-center">
                    <span className="text-sm text-content-secondary">消息详情</span>
                    <button
                      type="button"
                      onClick={() => setDetailMsg(null)}
                      className="ml-auto cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-content"
                    >
                      <X className="h-3.5 w-3.5" />
                    </button>
                  </div>

                  {/* 元信息：两列 label/value 网格 */}
                  <div className="grid grid-cols-[80px_1fr] gap-y-1.5">
                    <span className="text-content-faint">交换机</span>
                    <span className="break-all font-mono">{rowStr(detailMsg, "exchange") || "(默认)"}</span>
                    <span className="text-content-faint">路由键</span>
                    <span className="break-all font-mono text-primary-light">{rowStr(detailMsg, "routing_key") || "—"}</span>
                    <span className="text-content-faint">队列</span>
                    <span className="break-all font-mono">{rowStr(detailMsg, "queue") || msgQueue || "—"}</span>
                    <span className="text-content-faint">重投</span>
                    <span className="font-mono">{rowStr(detailMsg, "redelivered") ? "redelivered" : "—"}</span>
                    <span className="text-content-faint">大小</span>
                    <span className="font-mono">{payloadSize(detailMsg.payload)} B</span>
                    {detailScalarEntries.map(([label, value]) => (
                      <Fragment key={label}>
                        <span className="text-content-faint">{label}</span>
                        <span className="break-all font-mono">{value}</span>
                      </Fragment>
                    ))}
                  </div>

                  {/* Headers 键值表 */}
                  <div>
                    <div className="mb-1 text-content-faint">
                      Headers{detailHeaderEntries.length > 0 && <span>（{detailHeaderEntries.length}）</span>}
                    </div>
                    {detailHeaderEntries.length > 0 ? (
                      <table className="w-full text-[11px]">
                        <thead>
                          <tr className="text-content-faint">
                            <th className="w-[40%] text-left font-normal">Key</th>
                            <th className="text-left font-normal">Value</th>
                          </tr>
                        </thead>
                        <tbody>
                          {detailHeaderEntries.map(([k, v], hi) => (
                            <tr key={hi} className="border-t border-line-subtle">
                              <td className="break-all py-1 pr-2 font-mono text-primary-light">{k}</td>
                              <td className="break-all py-1 font-mono text-content">{v}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    ) : (
                      <div className="text-[11px] text-content-faint">（无 Header）</div>
                    )}
                  </div>

                  {/* Payload */}
                  <div>
                    <div className="mb-1 flex items-center">
                      <span className="text-content-faint">Payload</span>
                      <button
                        type="button"
                        onClick={() => copyText(str(detailMsg.payload), "Payload")}
                        className="ml-auto cursor-pointer rounded border border-line px-1.5 py-0.5 text-[11px] hover:border-primary/40 hover:text-primary"
                      >
                        复制 Payload
                      </button>
                    </div>
                    <pre className="max-h-[320px] overflow-auto whitespace-pre-wrap break-all rounded border border-line-subtle bg-surface-panel p-2 font-mono text-content">
                      {msgHex ? hexDump(str(detailMsg.payload)) : prettyPayload(detailMsg.payload)}
                    </pre>
                  </div>

                  <div className="flex gap-1">
                    <Button size="small" variant="outlined" onClick={() => copyText(str(detailMsg.payload), "Payload")}>
                      复制 Payload
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => openForward(detailMsg)}>
                      转发
                    </Button>
                  </div>
                </div>
              </aside>
            )}
          </div>

          {/* 重新发布弹窗 */}
          <Modal
            title="转发消息"
            open={fwdOpen}
            onCancel={() => setFwdOpen(false)}
            onOk={submitForward}
            okText="发送"
            cancelText="取消"
            destroyOnClose
            width={640}
          >
            <div className="space-y-3 py-2">
              <div className="text-xs text-content-muted">
                源：{rowStr(detailMsg ?? {}, "exchange") || "(默认)"} / 路由键 {rowStr(detailMsg ?? {}, "routing_key") || "—"} / 队列{" "}
                {rowStr(detailMsg ?? {}, "queue") || msgQueue || "—"}（转发会重新投递一条新消息）
              </div>
              <div>
                <div className="mb-1 text-xs text-content-muted">目标交换机（留空使用默认交换机）</div>
                <Select
                  value={fwdExchange}
                  onChange={setFwdExchange}
                  allowClear
                  showSearch
                  style={{ width: "100%" }}
                  options={exchangeOptions.map((q) => ({ label: q, value: q }))}
                />
              </div>
              <div>
                <div className="mb-1 text-xs text-content-muted">路由键</div>
                <Input value={fwdRouting} onChange={(e) => setFwdRouting(e.target.value)} className="font-mono" />
              </div>
              <div>
                <div className="mb-1 text-xs text-content-muted">Payload</div>
                <Input.TextArea
                  value={fwdPayload}
                  onChange={(e) => setFwdPayload(e.target.value)}
                  autoSize={{ minRows: 6, maxRows: 16 }}
                  className="font-mono"
                />
              </div>
              <div>
                <div className="mb-1 text-xs text-content-muted">Headers（可选 JSON）</div>
                <Input.TextArea
                  value={fwdHeaders}
                  onChange={(e) => setFwdHeaders(e.target.value)}
                  autoSize={{ minRows: 3, maxRows: 10 }}
                  className="font-mono"
                />
              </div>
            </div>
          </Modal>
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
            <span className="text-[11px] text-content-faint">投递到交换机，由绑定决定路由到哪些队列</span>
          </div>

          <div className="max-w-3xl space-y-2.5 rounded-lg border border-line-subtle bg-surface-panel p-3">
            <div className="grid grid-cols-1 gap-2.5 md:grid-cols-2">
              <div>
                <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                  交换机
                  <span className="text-[10px] text-content-faint">留空使用默认交换机</span>
                </div>
                <Select
                  value={pubExchange}
                  onChange={setPubExchange}
                  placeholder="选择交换机（可选）"
                  style={{ width: "100%" }}
                  showSearch
                  allowClear
                  options={exchangeOptions.map((q) => ({ label: q, value: q }))}
                />
              </div>
              <div>
                <div className="mb-1 text-xs text-content-muted">路由键（可选）</div>
                <Input
                  value={pubRouting}
                  onChange={(e) => setPubRouting(e.target.value)}
                  placeholder="如 order.created"
                  className="font-mono"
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
                消息内容
                <span className="text-danger">*</span>
                <span className="ml-auto text-[10px] text-content-faint">
                  {pubPayload.length} 字符 · Ctrl+Enter{" "}
                  {pubAdvOpen ? "投递" : "发布"}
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
                placeholder={'{"event":"test","ts":1700000000}'}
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
                <div>
                  <div className="mb-1 text-xs text-content-muted">消息头（可选，JSON）</div>
                  <Input.TextArea
                    value={pubHeaders}
                    onChange={(e) => setPubHeaders(e.target.value)}
                    placeholder={'{"type":"order"}'}
                    rows={3}
                    className="font-mono"
                  />
                </div>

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
                        rmq.cancelBatch(connId, batchJob.id).catch((e) =>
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
                      disabled={!pubPayload.trim()}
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
                  disabled={!pubPayload.trim()}
                >
                  发布
                </Button>
              )}
              <Button
                variant="outlined"
                disabled={!pubExchange && !pubRouting && !pubPayload && !pubHeaders}
                onClick={clearPub}
              >
                清空
              </Button>
              <span className="ml-auto text-[11px] text-content-faint">
                {!pubPayload.trim()
                  ? "先填写消息内容"
                  : batchJob?.status === "running"
                    ? `投递中：已发 ${batchJob.sent} / ${batchJob.total} 条`
                    : pubAdvOpen
                      ? loopMode
                        ? `每轮 ${pubCount} 条，间隔 ${loopCfg.intervalSec}s，上限 ${loopCfg.totalLimit} 条${loopCfg.maxRounds > 0 ? ` / ${loopCfg.maxRounds} 轮` : ""}`
                        : `将投递 ${pubCount} 条（单次上限 5000 条）`
                      : pubExchange
                        ? `将投递到交换机 ${pubExchange}${pubRouting ? `，路由键 ${pubRouting}` : ""}`
                        : `将投递到默认交换机${pubRouting ? `，路由键 ${pubRouting}` : ""}`}
              </span>
            </div>
          </div>
        </div>
      ),
    },
    {
      key: "vhosts",
      label: `VHost（${vhosts.length}）`,
      children: (
        <Table size="small" rowKey={(r) => rowStr(r, "name")} dataSource={vhosts} pagination={false} scroll={{ x: "max-content" }} columns={vhostColumns as never} />
      ),
    },
    {
      key: "users",
      label: `用户（${users.length}）`,
      children: (
        <Table size="small" rowKey={(r) => rowStr(r, "name")} dataSource={users} pagination={false} scroll={{ x: "max-content" }} columns={userColumns as never} />
      ),
    },
    {
      key: "permissions",
      label: `权限（${scoped(permissions).length}）`,
      children: (
        <Table size="small" rowKey={(r) => `${rowStr(r, "vhost")}/${rowStr(r, "user")}`} dataSource={scoped(permissions)} pagination={false} scroll={{ x: "max-content" }} columns={permissionColumns as never} />
      ),
    },
    {
      key: "policies",
      label: `策略（${scoped(policies).length}）`,
      children: (
        <Table size="small" rowKey={(r) => `${rowStr(r, "vhost")}/${rowStr(r, "name")}`} dataSource={scoped(policies)} pagination={false} scroll={{ x: "max-content" }} columns={policyColumns as never} />
      ),
    },
    {
      key: "parameters",
      label: "参数",
      children: (
        <div className="space-y-5">
          <div>
            <div className="mb-2 flex items-center justify-between">
              <div className="text-xs font-medium text-content-secondary">VHost 运行参数</div>
              <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={openCreateParameter}>新建参数</Button>
            </div>
            <Table size="small" rowKey={(r) => `${rowStr(r, "component")}/${rowStr(r, "vhost")}/${rowStr(r, "name")}`} dataSource={scoped(parameters)} pagination={false} scroll={{ x: "max-content" }} columns={parameterColumns as never} />
          </div>
          <div>
            <div className="mb-2 flex items-center justify-between">
              <div className="text-xs font-medium text-content-secondary">全局运行参数</div>
              <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={openCreateGlobalParameter}>新建全局参数</Button>
            </div>
            <Table size="small" rowKey={(r) => rowStr(r, "name")} dataSource={globalParameters} pagination={false} scroll={{ x: "max-content" }} columns={globalParameterColumns as never} />
          </div>
        </div>
      ),
    },
    {
      key: "definitions",
      label: "定义导入导出",
      children: (
        <div className="max-w-2xl space-y-4">
          <div className="omni-panel p-4">
            <div className="mb-1 text-sm font-medium text-content">导出集群定义</div>
            <div className="mb-3 text-xs text-content-muted">导出除消息外的全部元数据：交换机、队列、绑定、用户、vhost、权限、参数与策略。</div>
            <Button icon={<Download className="h-4 w-4" />} onClick={exportDefinitions}>下载定义 JSON</Button>
          </div>
          <div className="omni-panel p-4">
            <div className="mb-1 text-sm font-medium text-content">导入集群定义</div>
            <div className="mb-3 text-xs text-content-muted">与现有定义合并；不可变对象（交换机/队列/绑定）冲突时保留现有定义。建议先导出备份。</div>
            <Upload accept="application/json,.json" showUploadList={false} beforeUpload={(file) => { importDefinitions(file); return false; }}>
              <Button icon={<UploadCloud className="h-4 w-4" />}>选择定义文件导入</Button>
            </Upload>
          </div>
        </div>
      ),
    },
    {
      key: "topic-permissions",
      label: `主题权限（${scoped(topicPerms).length}）`,
      children: (
        <Table size="small" rowKey={(r) => `${rowStr(r, "vhost")}/${rowStr(r, "user")}`} dataSource={scoped(topicPerms)} pagination={false} scroll={{ x: "max-content" }} columns={topicPermColumns as never} />
      ),
    },
    {
      key: "operator-policies",
      label: `运维策略（${scoped(opPolicies).length}）`,
      children: (
        <Table size="small" rowKey={(r) => `${rowStr(r, "vhost")}/${rowStr(r, "name")}`} dataSource={scoped(opPolicies)} pagination={false} scroll={{ x: "max-content" }} columns={opPolicyColumns as never} />
      ),
    },
    {
      key: "user-limits",
      label: `用户限额（${userLimits.length}）`,
      children: (
        <Table size="small" rowKey={(r) => rowStr(r, "user")} dataSource={userLimits} pagination={false} scroll={{ x: "max-content" }} columns={userLimitColumns as never} />
      ),
    },
    {
      key: "vhost-limits",
      label: `VHost 限额（${vhostLimits.length}）`,
      children: (
        <Table size="small" rowKey={(r) => rowStr(r, "vhost")} dataSource={vhostLimits} pagination={false} scroll={{ x: "max-content" }} columns={vhostLimitColumns as never} />
      ),
    },
  ];

  const groupItems = tabItems.filter((item) => activeGroup.tabs.includes(item.key));
  // 单叶子分组：一级分组名已是页面名，不再渲染重复的二级胶囊导航
  const singleGroup = groupItems.length <= 1;

  return (
    <div className="flex h-full flex-col">
      <ConnBar
        conn={conn}
        extra={
          <div className="flex items-center gap-2">
            <Select
              size="small"
              value={vhostFilter}
              onChange={setVhostFilter}
              style={{ width: 180 }}
              options={[{ label: "全部 vhost", value: "" }, ...vhostOptions.map((v) => ({ label: v, value: v }))]}
            />
            <Button size="small" type="text" icon={<RefreshCw className="h-3.5 w-3.5" />} loading={loading} onClick={loadAll} />
          </div>
        }
      />

      <div className="flex min-h-0 flex-1 flex-col p-4">
        <div className="mb-3 flex items-center gap-1 border-b border-line">
          {TAB_GROUPS.map((g) => {
            const active = g.key === activeGroup.key;
            return (
              <button
                key={g.key}
                type="button"
                onClick={() => switchGroup(g.key)}
                className={cn(
                  "relative px-3 py-2 text-[13px] transition-colors",
                  active ? "font-medium text-content" : "text-content-muted hover:text-content"
                )}
              >
                {g.label}
                {active && <span className="absolute inset-x-3 -bottom-px h-[2px] rounded-full bg-primary" />}
              </button>
            );
          })}
        </div>
        <Tabs
          className={singleGroup ? "omni-tabs-pills omni-tabs-pills-single omni-tabs-fill" : "omni-tabs-pills omni-tabs-fill"}
          activeKey={tab}
          onChange={setTab}
          items={groupItems.map((item) => {
            // 交换机 / 队列 / 绑定页签头部提供新建入口
            if (item.key === "exchanges") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateExchange(); }} />
                </span>
              ) };
            }
            if (item.key === "queues") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateQueue(); }} />
                </span>
              ) };
            }
            if (item.key === "bindings") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateBinding(); }} />
                </span>
              ) };
            }
            if (item.key === "vhosts") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateVhost(); }} />
                </span>
              ) };
            }
            if (item.key === "users") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateUser(); }} />
                </span>
              ) };
            }
            if (item.key === "permissions") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openGrantPermission(); }} />
                </span>
              ) };
            }
            if (item.key === "policies") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreatePolicy(); }} />
                </span>
              ) };
            }
            if (item.key === "topic-permissions") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateTopicPerm(); }} />
                </span>
              ) };
            }
            if (item.key === "operator-policies") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateOpPolicy(); }} />
                </span>
              ) };
            }
            if (item.key === "user-limits") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateUserLimit(); }} />
                </span>
              ) };
            }
            if (item.key === "vhost-limits") {
              return { ...item, label: (
                <span className="inline-flex items-center gap-2">
                  {item.label}
                  <Button size="small" type="text" icon={<Plus className="h-3.5 w-3.5" />} onClick={(e) => { e.stopPropagation(); openCreateVhostLimit(); }} />
                </span>
              ) };
            }
            return item;
          })}
        />
      </div>

      {/* 新建交换机 */}
      <Modal title="新建交换机" open={exOpen} onCancel={() => setExOpen(false)} onOk={submitCreateExchange} okText="创建" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">交换机名</div>
            <Input value={exForm.name} onChange={(e) => setExForm({ ...exForm, name: e.target.value })} placeholder="例如：order-events" />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">类型</div>
            <Select value={exForm.type} onChange={(v) => setExForm({ ...exForm, type: v })} style={{ width: "100%" }} options={EXCHANGE_TYPES.map((t) => ({ label: t, value: t }))} />
          </div>
          <div className="flex flex-wrap gap-4">
            <Checkbox checked={exForm.durable} onChange={(e) => setExForm({ ...exForm, durable: e.target.checked })}>持久化</Checkbox>
            <Checkbox checked={exForm.autoDelete} onChange={(e) => setExForm({ ...exForm, autoDelete: e.target.checked })}>自动删除</Checkbox>
            <Checkbox checked={exForm.internal} onChange={(e) => setExForm({ ...exForm, internal: e.target.checked })}>内部交换机</Checkbox>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">参数（JSON，可选）</div>
            <Input.TextArea value={exForm.args} onChange={(e) => setExForm({ ...exForm, args: e.target.value })} rows={3} className="font-mono" placeholder={'{"x-delayed-type":"direct"}'} />
          </div>
        </div>
      </Modal>

      {/* 新建队列 */}
      <Modal title="新建队列" open={qOpen} onCancel={() => setQOpen(false)} onOk={submitCreateQueue} okText="创建" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">队列名</div>
            <Input value={qForm.name} onChange={(e) => setQForm({ ...qForm, name: e.target.value })} placeholder="例如：order-queue" />
          </div>
          <div className="flex flex-wrap gap-4">
            <Checkbox checked={qForm.durable} onChange={(e) => setQForm({ ...qForm, durable: e.target.checked })}>持久化</Checkbox>
            <Checkbox checked={qForm.autoDelete} onChange={(e) => setQForm({ ...qForm, autoDelete: e.target.checked })}>自动删除</Checkbox>
            <Checkbox checked={qForm.exclusive} onChange={(e) => setQForm({ ...qForm, exclusive: e.target.checked })}>独占</Checkbox>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">参数（JSON，可选）</div>
            <Input.TextArea value={qForm.args} onChange={(e) => setQForm({ ...qForm, args: e.target.value })} rows={3} className="font-mono" placeholder={'{"x-message-ttl": 86400000}'} />
          </div>
        </div>
      </Modal>

      {/* 新建绑定 */}
      <Modal title="新建绑定" open={bindOpen} onCancel={() => setBindOpen(false)} onOk={submitCreateBinding} okText="绑定" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">源交换机</div>
            <Select value={bindForm.source} onChange={(v) => setBindForm({ ...bindForm, source: v })} style={{ width: "100%" }} showSearch options={exchangeOptions.map((q) => ({ label: q, value: q }))} />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">目标类型</div>
              <Select
                value={bindForm.destType}
                onChange={(v: "q" | "e") => setBindForm({ ...bindForm, destType: v, destination: "" })}
                style={{ width: "100%" }}
                options={[{ label: "队列 (q)", value: "q" }, { label: "交换机 (e)", value: "e" }]}
              />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">目标</div>
              <Select value={bindForm.destination} onChange={(v) => setBindForm({ ...bindForm, destination: v })} style={{ width: "100%" }} showSearch options={bindDestOptions.map((q) => ({ label: q, value: q }))} />
            </div>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">路由键</div>
            <Input value={bindForm.routingKey} onChange={(e) => setBindForm({ ...bindForm, routingKey: e.target.value })} placeholder="例如：order.#" />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">参数（JSON，可选）</div>
            <Input.TextArea value={bindForm.args} onChange={(e) => setBindForm({ ...bindForm, args: e.target.value })} rows={3} className="font-mono" placeholder="{}" />
          </div>
        </div>
      </Modal>

      {/* 新建 VHost */}
      <Modal title="新建 VHost" open={vhostOpen} onCancel={() => setVhostOpen(false)} onOk={submitUpsertVhost} okText="创建" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">名称</div>
            <Input value={vhostForm.name} onChange={(e) => setVhostForm({ ...vhostForm, name: e.target.value })} placeholder="例如：prod" />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">描述（可选）</div>
            <Input value={vhostForm.description} onChange={(e) => setVhostForm({ ...vhostForm, description: e.target.value })} />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">标签（逗号分隔，可选）</div>
            <Input value={vhostForm.tags} onChange={(e) => setVhostForm({ ...vhostForm, tags: e.target.value })} placeholder="accounts,production" />
          </div>
          <Checkbox checked={vhostForm.tracing} onChange={(e) => setVhostForm({ ...vhostForm, tracing: e.target.checked })}>启用追踪</Checkbox>
        </div>
      </Modal>

      {/* 新建用户 */}
      <Modal title="新建用户" open={userOpen} onCancel={() => setUserOpen(false)} onOk={submitUpsertUser} okText="创建" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">用户名</div>
            <Input value={userForm.name} onChange={(e) => setUserForm({ ...userForm, name: e.target.value })} placeholder="例如：app-user" />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">密码（留空则不设置密码）</div>
            <Input.Password value={userForm.password} onChange={(e) => setUserForm({ ...userForm, password: e.target.value })} />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">标签（角色）</div>
            <Select
              mode="multiple"
              value={userForm.tags}
              onChange={(v: string[]) => setUserForm({ ...userForm, tags: v })}
              style={{ width: "100%" }}
              options={USER_TAGS.map((t) => ({ label: t, value: t }))}
            />
          </div>
        </div>
      </Modal>

      {/* 授予权限 */}
      <Modal title="授予权限" open={permOpen} onCancel={() => setPermOpen(false)} onOk={submitGrantPermission} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">VHost</div>
              <Select value={permForm.vhost} onChange={(v) => setPermForm({ ...permForm, vhost: v })} style={{ width: "100%" }} showSearch options={vhostOptions.map((v) => ({ label: v, value: v }))} />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">用户</div>
              <Select value={permForm.user} onChange={(v) => setPermForm({ ...permForm, user: v })} style={{ width: "100%" }} showSearch options={users.map((u) => ({ label: rowStr(u, "name"), value: rowStr(u, "name") }))} />
            </div>
          </div>
          <div className="grid grid-cols-3 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">配置正则</div>
              <Input value={permForm.configure} onChange={(e) => setPermForm({ ...permForm, configure: e.target.value })} placeholder=".*" />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">写正则</div>
              <Input value={permForm.write} onChange={(e) => setPermForm({ ...permForm, write: e.target.value })} placeholder=".*" />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">读正则</div>
              <Input value={permForm.read} onChange={(e) => setPermForm({ ...permForm, read: e.target.value })} placeholder=".*" />
            </div>
          </div>
        </div>
      </Modal>

      {/* 新建策略 */}
      <Modal title="新建策略" open={policyOpen} onCancel={() => setPolicyOpen(false)} onOk={submitUpsertPolicy} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">VHost</div>
              <Select value={policyForm.vhost} onChange={(v) => setPolicyForm({ ...policyForm, vhost: v })} style={{ width: "100%" }} showSearch options={vhostOptions.map((v) => ({ label: v, value: v }))} />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">策略名</div>
              <Input value={policyForm.name} onChange={(e) => setPolicyForm({ ...policyForm, name: e.target.value })} placeholder="例如：max-length" />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">匹配模式（正则）</div>
              <Input value={policyForm.pattern} onChange={(e) => setPolicyForm({ ...policyForm, pattern: e.target.value })} placeholder="^order." />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">作用对象</div>
              <Select value={policyForm.applyTo} onChange={(v) => setPolicyForm({ ...policyForm, applyTo: v })} style={{ width: "100%" }} options={[
                { label: "队列 queues", value: "queues" },
                { label: "交换机 exchanges", value: "exchanges" },
                { label: "全部 all", value: "all" },
              ]} />
            </div>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">优先级</div>
            <InputNumber min={0} value={policyForm.priority} onChange={(v) => setPolicyForm({ ...policyForm, priority: v ?? 0 })} style={{ width: "100%" }} />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">定义（JSON）</div>
            <Input.TextArea value={policyForm.definition} onChange={(e) => setPolicyForm({ ...policyForm, definition: e.target.value })} rows={3} className="font-mono" placeholder='{"max-length": 100000}' />
          </div>
        </div>
      </Modal>

      {/* 新建 VHost 参数 */}
      <Modal title="新建 VHost 参数" open={paramOpen} onCancel={() => setParamOpen(false)} onOk={submitUpsertParameter} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">组件</div>
              <Input value={paramForm.component} onChange={(e) => setParamForm({ ...paramForm, component: e.target.value })} placeholder="federation-upstream" />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">VHost</div>
              <Select value={paramForm.vhost} onChange={(v) => setParamForm({ ...paramForm, vhost: v })} style={{ width: "100%" }} showSearch options={vhostOptions.map((v) => ({ label: v, value: v }))} />
            </div>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">参数名</div>
            <Input value={paramForm.name} onChange={(e) => setParamForm({ ...paramForm, name: e.target.value })} />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">值（JSON 或字符串）</div>
            <Input.TextArea value={paramForm.value} onChange={(e) => setParamForm({ ...paramForm, value: e.target.value })} rows={3} className="font-mono" placeholder='{"uri": "amqp://..."}' />
          </div>
        </div>
      </Modal>

      {/* 新建全局参数 */}
      <Modal title="新建全局参数" open={globalParamOpen} onCancel={() => setGlobalParamOpen(false)} onOk={submitUpsertGlobalParameter} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">参数名</div>
            <Input value={globalParamForm.name} onChange={(e) => setGlobalParamForm({ ...globalParamForm, name: e.target.value })} placeholder="cluster_name" />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">值（JSON 或字符串）</div>
            <Input.TextArea value={globalParamForm.value} onChange={(e) => setGlobalParamForm({ ...globalParamForm, value: e.target.value })} rows={3} className="font-mono" placeholder="prod-cluster" />
          </div>
        </div>
      </Modal>

      {/* 授予主题权限 */}
      <Modal title="授予主题权限" open={topicPermOpen} onCancel={() => setTopicPermOpen(false)} onOk={submitUpsertTopicPerm} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">VHost</div>
              <Select value={topicPermForm.vhost} onChange={(v) => setTopicPermForm({ ...topicPermForm, vhost: v })} style={{ width: "100%" }} showSearch options={vhostOptions.map((v) => ({ label: v, value: v }))} />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">用户</div>
              <Select value={topicPermForm.user} onChange={(v) => setTopicPermForm({ ...topicPermForm, user: v })} style={{ width: "100%" }} showSearch options={users.map((u) => ({ label: rowStr(u, "name"), value: rowStr(u, "name") }))} />
            </div>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">主题交换器</div>
            <Input value={topicPermForm.exchange} onChange={(e) => setTopicPermForm({ ...topicPermForm, exchange: e.target.value })} placeholder="amq.topic" />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">写正则</div>
              <Input value={topicPermForm.write} onChange={(e) => setTopicPermForm({ ...topicPermForm, write: e.target.value })} placeholder=".*" />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">读正则</div>
              <Input value={topicPermForm.read} onChange={(e) => setTopicPermForm({ ...topicPermForm, read: e.target.value })} placeholder=".*" />
            </div>
          </div>
        </div>
      </Modal>

      {/* 新建运维策略 */}
      <Modal title="新建运维策略" open={opPolicyOpen} onCancel={() => setOpPolicyOpen(false)} onOk={submitUpsertOpPolicy} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">VHost</div>
              <Select value={opPolicyForm.vhost} onChange={(v) => setOpPolicyForm({ ...opPolicyForm, vhost: v })} style={{ width: "100%" }} showSearch options={vhostOptions.map((v) => ({ label: v, value: v }))} />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">策略名</div>
              <Input value={opPolicyForm.name} onChange={(e) => setOpPolicyForm({ ...opPolicyForm, name: e.target.value })} placeholder="例如：op-max-length" />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">匹配模式（正则）</div>
              <Input value={opPolicyForm.pattern} onChange={(e) => setOpPolicyForm({ ...opPolicyForm, pattern: e.target.value })} placeholder="^amq." />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">作用对象</div>
              <Select value={opPolicyForm.applyTo} onChange={(v) => setOpPolicyForm({ ...opPolicyForm, applyTo: v })} style={{ width: "100%" }} options={[
                { label: "队列 queues", value: "queues" },
                { label: "交换机 exchanges", value: "exchanges" },
                { label: "全部 all", value: "all" },
              ]} />
            </div>
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">优先级</div>
            <InputNumber min={0} value={opPolicyForm.priority} onChange={(v) => setOpPolicyForm({ ...opPolicyForm, priority: v ?? 0 })} style={{ width: "100%" }} />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">定义（JSON）</div>
            <Input.TextArea value={opPolicyForm.definition} onChange={(e) => setOpPolicyForm({ ...opPolicyForm, definition: e.target.value })} rows={3} className="font-mono" placeholder='{"expires": 100}' />
          </div>
        </div>
      </Modal>

      {/* 设置用户限额 */}
      <Modal title="设置用户限额" open={userLimitOpen} onCancel={() => setUserLimitOpen(false)} onOk={submitUpsertUserLimit} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">用户</div>
            <Select value={userLimitForm.user} onChange={(v) => setUserLimitForm({ ...userLimitForm, user: v })} style={{ width: "100%" }} showSearch options={users.map((u) => ({ label: rowStr(u, "name"), value: rowStr(u, "name") }))} />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">限额类型</div>
              <Select value={userLimitForm.type} onChange={(v) => setUserLimitForm({ ...userLimitForm, type: v })} style={{ width: "100%" }} options={[
                { label: "最大连接数 max-connections", value: "max-connections" },
                { label: "最大通道数 max-channels", value: "max-channels" },
              ]} />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">限额值</div>
              <InputNumber min={0} value={userLimitForm.value} onChange={(v) => setUserLimitForm({ ...userLimitForm, value: v ?? 0 })} style={{ width: "100%" }} />
            </div>
          </div>
        </div>
      </Modal>

      {/* 设置 VHost 限额 */}
      <Modal title="设置 VHost 限额" open={vhostLimitOpen} onCancel={() => setVhostLimitOpen(false)} onOk={submitUpsertVhostLimit} okText="保存" cancelText="取消" destroyOnClose>
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">VHost</div>
            <Select value={vhostLimitForm.vhost} onChange={(v) => setVhostLimitForm({ ...vhostLimitForm, vhost: v })} style={{ width: "100%" }} showSearch options={vhostOptions.map((v) => ({ label: v, value: v }))} />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">限额类型</div>
              <Select value={vhostLimitForm.type} onChange={(v) => setVhostLimitForm({ ...vhostLimitForm, type: v })} style={{ width: "100%" }} options={[
                { label: "最大连接数 max-connections", value: "max-connections" },
                { label: "最大队列数 max-queues", value: "max-queues" },
              ]} />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">限额值</div>
              <InputNumber min={0} value={vhostLimitForm.value} onChange={(v) => setVhostLimitForm({ ...vhostLimitForm, value: v ?? 0 })} style={{ width: "100%" }} />
            </div>
          </div>
        </div>
      </Modal>

      {/* 详情抽屉 */}
      <Drawer open={!!detail} title={detail?.title} onClose={() => setDetail(null)} width={480}>
        {detail && (
          <div className="space-y-3">
            {detail.rows.map(([k, v]) => (
              <div key={k} className="flex items-start gap-2 text-xs">
                <span className="w-28 shrink-0 text-content-muted">{k}</span>
                <div className="min-w-0 flex-1 break-all text-content">{v}</div>
              </div>
            ))}
          </div>
        )}
      </Drawer>
    </div>
  );
}
