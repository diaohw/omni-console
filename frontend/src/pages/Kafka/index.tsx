import { toastError, errText } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import ConnOffline from "../../components/ui/ConnOffline";
import { useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import {
  ListTree,
  Users,
  RefreshCw,
  Send,
  Loader2,
  AlertCircle,
  Plus,
  Trash2,
  Server,
  MonitorSmartphone,
  Download,
  RotateCcw,
  Search,
  Settings2,
  ChevronDown,
  ChevronRight,
  X,
  Wrench,
} from "lucide-react";
import {
  App,
  AutoComplete,
  Button,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Radio,
  Select,
  Table,
} from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";
import {
  listTopics,
  listGroups,
  listMessages,
  messagesStreamUrl,
  listPartitions,
  listGroupLags,
  produceMessage,
  getCluster,
  createTopic,
  deleteTopic,
  listGroupMembers,
  deleteGroup,
  resetGroupOffsets,
  deleteRecords,
  getTopicConfigs,
  alterTopicConfigs,
  increasePartitions,
  searchMessages,
  importGroupOffsets,
  cleanEmptyGroups,
  getTopicStats,
  reassignPartitions,
  electLeaders,
  batchDeleteTopics,
  getClusterHealth,
  getBrokerConfigs,
  alterBrokerConfigs,
  getLogDirs,
  getACLs,
  createACL,
  deleteACL,
  // Schema Registry
  getSubjects,
  getSubjectSchema,
  startSim,
  openSimStream,
  awaitSimTerminal,
  cancelSim,
} from "../../api/kafka";
import type {
  TopicInfo,
  KafkaMessage,
  PartitionInfo,
  GroupLag,
  ClusterInfo,
  GroupMember,
  OffsetResetResult,
  RecordTrim,
  TopicConfig,
  ResetStrategy,
  SearchResult,
  TopicStat,
  PartitionAssignment,
  ClusterHealth,
  BrokerConfig,
  LogDir,
  ACLRule,
  PartitionHealth,
  SchemaSubject,
  SchemaVersion,
  SimJob,
} from "../../api/kafka";

type Tab =
  "messages" | "partitions" | "configs" | "cluster" | "clients" | "schema";

const TAB_LABEL: Record<Tab, string> = {
  messages: "消息",
  partitions: "分区",
  configs: "配置",
  cluster: "集群",
  clients: "客户端",
  schema: "Schema",
};

// 值看起来像 JSON 就格式化，否则原样返回——比一律 pretty 更安全（纯文本消息不该被动)。
function pretty(v: string): string {
  const t = v.trim();
  if (
    (t.startsWith("{") && t.endsWith("}")) ||
    (t.startsWith("[") && t.endsWith("]"))
  ) {
    try {
      return JSON.stringify(JSON.parse(t), null, 2);
    } catch {
      return v;
    }
  }
  return v;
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

function fmtTime(ms: number): string {
  return new Date(ms).toLocaleString("zh-CN", { hour12: false });
}

export default function KafkaPage() {
  const { message, modal } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  // 早退下沉到 hooks 之后后，此处不再有 TS 窄化；hook/函数区统一用非空别名，行为与原先 connId || "" 一致
  const cid = connId ?? "";
  const conn = useConnectionStore((s) =>
    s.connections.find((c) => c.id === cid),
  );
  const [topics, setTopics] = useState<TopicInfo[]>([]);
  const [groups, setGroups] = useState<string[]>([]);
  const [selected, setSelected] = useState("");
  const [selectedGroup, setSelectedGroup] = useState("");
  const [messages, setMessages] = useState<KafkaMessage[]>([]);
  const [partitions, setPartitions] = useState<PartitionInfo[]>([]);
  const [lags, setLags] = useState<GroupLag[]>([]);
  const [offset, setOffset] = useState(0);
  const [tab, setTab] = useState<Tab>("messages");
  const [prodKey, setProdKey] = useState("");
  const [prodValue, setProdValue] = useState("");
  /** 发送目标：普通发送发一条，批量投递按每主题 N 条铺开 */
  const [prodTopics, setProdTopics] = useState<string[]>([]);
  /** 高级配置展开态：与普通发送共用同一套主题 / Key / Value */
  const [advOpen, setAdvOpen] = useState(false);
  /** 高级里的循环开关：打开后主按钮走「循环投递」，不再单独放一个按钮 */
  const [loopMode, setLoopMode] = useState(false);
  // 调试工具：左侧入口，默认「发送消息」，高级配置按需展开
  const [toolsOpen, setToolsOpen] = useState(false);
  const [cluster, setCluster] = useState<ClusterInfo | null>(null);
  const [members, setMembers] = useState<GroupMember[]>([]);
  const [configs, setConfigs] = useState<TopicConfig[]>([]);
  const [showAllConfigs, setShowAllConfigs] = useState(false);
  // 元数据（主题/消费者组/集群）是进入页面就发的请求，成功/失败都要有明确反馈，
  // 否则 broker 不可达时左栏只会一直空白，看起来像「卡住」。
  const [loadingMeta, setLoadingMeta] = useState(false);
  const [metaError, setMetaError] = useState("");
  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);

  // 新建主题
  const [createOpen, setCreateOpen] = useState(false);
  const [newTopic, setNewTopic] = useState("");
  const [newPartitions, setNewPartitions] = useState(3);
  const [newReplication, setNewReplication] = useState(1);
  // 增加分区
  const [partOpen, setPartOpen] = useState(false);
  const [partTotal, setPartTotal] = useState(1);
  // 重置位点
  const [resetOpen, setResetOpen] = useState(false);
  const [resetStrategy, setResetStrategy] = useState<ResetStrategy>("latest");
  const [resetTopic, setResetTopic] = useState("");
  const [resetOffset, setResetOffset] = useState(0);
  const [resetTs, setResetTs] = useState("");
  const [resetPreview, setResetPreview] = useState<OffsetResetResult[] | null>(
    null,
  );
  // 删除消息
  const [trimOpen, setTrimOpen] = useState(false);
  const [trimMode, setTrimMode] = useState<"end" | "offset">("offset");
  // 按分区填目标 offset（键是分区号字符串）；offset 语义是「删到这个 offset 之前」
  const [trimOffsets, setTrimOffsets] = useState<Record<string, number>>({});
  const [trimPreview, setTrimPreview] = useState<RecordTrim[] | null>(null);
  // 配置编辑
  const [cfgEdit, setCfgEdit] = useState<{ key: string; value: string } | null>(
    null,
  );
  // 消息过滤
  const [filter, setFilter] = useState("");
  // 消息浏览增强：分区筛选 / 时间跳转 / tail / Hex / 服务端搜索 / 单条转发
  const [partFilter, setPartFilter] = useState<string>("all");
  const [tsJump, setTsJump] = useState("");
  // 消息浏览顺序：asc 从 offset 往后读；desc 只看最近 limit 条、按时间从新到旧
  const [msgOrder, setMsgOrder] = useState<"asc" | "desc">("asc");
  // desc 翻更早一页的游标（毫秒），0 表示最新一页
  const [descBefore, setDescBefore] = useState(0);
  const [tailOn, setTailOn] = useState(false);
  const [hexView, setHexView] = useState(false);
  const [scanQ, setScanQ] = useState("");
  const [scanField, setScanField] = useState("any");
  const [scanning, setScanning] = useState(false);
  const [scanRes, setScanRes] = useState<SearchResult | null>(null);
  const [fwd, setFwd] = useState<KafkaMessage | null>(null);
  const [fwdTopic, setFwdTopic] = useState("");
  const [fwdKey, setFwdKey] = useState("");
  const [fwdValue, setFwdValue] = useState("");
  // 消息详情：表格行点击后在右侧面板展示完整内容
  const [detailMsg, setDetailMsg] = useState<KafkaMessage | null>(null);
  // 空组清理 / 位点导入
  const [cleanOpen, setCleanOpen] = useState(false);
  const [cleanList, setCleanList] = useState<string[]>([]);
  const [importOpen, setImportOpen] = useState(false);
  const [importText, setImportText] = useState("");
  const [importPreview, setImportPreview] = useState<
    OffsetResetResult[] | null
  >(null);
  // 主题治理：内部主题过滤、消息量、批量删除、副本重分配
  const [stats, setStats] = useState<TopicStat[]>([]);
  const [showInternal, setShowInternal] = useState(false);
  const [batchMode, setBatchMode] = useState(false);
  const [picked, setPicked] = useState<string[]>([]);
  const [reassignOpen, setReassignOpen] = useState(false);
  const [reassignPlan, setReassignPlan] = useState<PartitionAssignment[]>([]);
  // 集群运维：分区健康 / broker 配置 / ACL / 日志目录（进入集群页签才拉，避免拖慢首屏）
  const [health, setHealth] = useState<ClusterHealth | null>(null);
  const [opsLoading, setOpsLoading] = useState(false);
  const [brokerCfg, setBrokerCfg] = useState<BrokerConfig[]>([]);
  const [brokerSel, setBrokerSel] = useState<number | "all">("all");
  const [brokerQ, setBrokerQ] = useState("");
  const [brokerEdit, setBrokerEdit] = useState<BrokerConfig | null>(null);
  const [brokerNewValue, setBrokerNewValue] = useState("");
  const [logDirs, setLogDirs] = useState<LogDir[]>([]);
  const [acls, setAcls] = useState<ACLRule[]>([]);
  const [aclOpen, setAclOpen] = useState(false);
  const [aclForm, setAclForm] = useState({
    principal: "",
    host: "*",
    resourceType: "topic" as "topic" | "group" | "cluster",
    resourceName: "",
    operation: "read",
    permission: "allow" as "allow" | "deny",
    pattern: "literal" as "literal" | "prefixed",
  });
  // Schema Registry
  const [subjects, setSubjects] = useState<SchemaSubject[]>([]);
  const [srError, setSrError] = useState("");
  const [srPick, setSrPick] = useState("");
  const [srVersion, setSrVersion] = useState("");
  const [srSchema, setSrSchema] = useState<SchemaVersion | null>(null);
  const [srLoading, setSrLoading] = useState(false);
  // 批量投递配置：主题与 Value 和「发送消息」共用，这里只放批量专属参数
  const [simForm, setSimForm] = useState({
    groups: [] as string[],
    count: 1,
    rate: 1,
    partition: -1,
    headers: [] as { key: string; value: string }[],
  });
  const [simJob, setSimJob] = useState<SimJob | null>(null);
  const [simStarting, setSimStarting] = useState(false);
  /** 本次投递的目标主题，任务结束后用它刷新左栏条数 */
  const [simTargets, setSimTargets] = useState<string[]>([]);
  // 循环（定时）发送：定时器在前端，关页面即停
  const [simLoop, setSimLoop] = useState({
    intervalSec: 5,
    totalLimit: 1000,
    maxRounds: 0,
    failLimit: 5,
  });
  const [simLoopStat, setSimLoopStat] = useState<{
    running: boolean;
    rounds: number;
    sent: number;
    failed: number;
    reason: string;
  }>({ running: false, rounds: 0, sent: 0, failed: 0, reason: "" });
  const simLoopToken = useRef<{ stop: boolean } | null>(null);

  const load = () => {
    if (!cid) return;
    // 切换连接时先清空上一连接残留：只展示当前连接在册的活跃组/主题，
    // 不保留历史位点对应的 Dead 组或旧连接数据。
    setTopics([]);
    setGroups([]);
    setMembers([]);
    setCluster(null);
    setStats([]);
    setAcls([]);
    setHealth(null);
    setBrokerCfg([]);
    setLogDirs([]);
    setSubjects([]);
    setSelected("");
    setSelectedGroup("");
    setMessages([]);
    setDetailMsg(null);
    setLoadingMeta(true);
    setMetaError("");
    setOffline(false);
    Promise.allSettled([
      listTopics(cid),
      listGroups(cid),
      getCluster(cid),
      listGroupMembers(cid),
    ]).then(([t, g, c, m]) => {
      const errors: string[] = [];
      if (t.status === "fulfilled") {
        setTopics(t.value ?? []);
      } else {
        errors.push(`主题：${errText(t.reason)}`);
      }
      if (g.status === "fulfilled") {
        setGroups(g.value ?? []);
      } else {
        errors.push(`消费者组：${errText(g.reason)}`);
      }
      if (c.status === "fulfilled") {
        setCluster(c.value ?? null);
      } else {
        errors.push(`集群信息：${errText(c.reason)}`);
      }
      if (m.status === "fulfilled") {
        setMembers(m.value ?? []);
      } else {
        // 客户端列表依赖 DescribeGroups 权限，部分集群会拒绝，不占主要错误位
        setMembers([]);
      }
      const rejected = [t, g, c].filter(
        (x) => x.status === "rejected"
      ) as PromiseRejectedResult[];
      const offlineHit = rejected.some((x) => isOfflineError(x.reason));
      if (offlineHit) setOffline(true);
      setMetaError(errors.join("\n"));
      setLoadingMeta(false);
      if (errors.length && !offlineHit) {
        const first = rejected[0];
        toastError("读取 Kafka 元数据失败", first?.reason);
      }
    });
    getTopicStats(cid)
      .then(setStats)
      .catch(() => setStats([]));
  };

  // 集群运维数据：健康的失败要提示，配置/ACL/日志目录大多受 broker 权限或
  // authorizer 开关影响，失败了只做静默降级，避免页签被三条错误淹没。
  const loadOps = () => {
    if (!cid) return;
    setOpsLoading(true);
    Promise.allSettled([
      getClusterHealth(cid),
      getBrokerConfigs(cid, []),
      getLogDirs(cid),
      getACLs(cid),
    ]).then(([h, bc, ld, ac]) => {
      if (h.status === "fulfilled") setHealth(h.value);
      else {
        setHealth(null);
        toastError("读取分区健康失败", h.reason);
      }
      setBrokerCfg(bc.status === "fulfilled" ? (bc.value ?? []) : []);
      setLogDirs(ld.status === "fulfilled" ? (ld.value ?? []) : []);
      setAcls(ac.status === "fulfilled" ? (ac.value ?? []) : []);
      setOpsLoading(false);
    });
  };

  const loadSchema = () => {
    if (!cid) return;
    setSrLoading(true);
    getSubjects(cid)
      .then((list) => {
        setSubjects(list);
        setSrError("");
      })
      .catch((e) => {
        setSubjects([]);
        setSrError(errText(e));
      })
      .finally(() => setSrLoading(false));
  };

  const openSchema = (subject: string, version: string) => {
    if (!cid) return;
    setSrPick(subject);
    setSrVersion(version);
    setSrSchema(null);
    getSubjectSchema(cid, subject, version || "latest")
      .then(setSrSchema)
      .catch((e) => toastError("读取 schema 失败", e));
  };

  const buildSimRequest = (count: number) => {
    const headers: Record<string, string> = {};
    simForm.headers
      .filter((h) => h.key.trim())
      .forEach((h) => {
        headers[h.key.trim()] = h.value;
      });
    return {
      topics: prodTopics,
      groups: simForm.groups,
      count,
      rate: simForm.rate,
      partition: simForm.partition,
      // Key / Value 与「发送消息」共用同一套输入：Key 留空就是无 key，
      // 填了可写 {{seq}} {{uuid}} {{ts}} {{topic}} 占位符
      keyTemplate: prodKey,
      valueTemplate: prodValue,
      headers,
    };
  };

  /** 投递结束后把左栏「N 条」和消息列表拉一次，否则看着像没投进去 */
  const refreshAfterSim = (topics: string[]) => {
    if (!cid) return;
    getTopicStats(cid)
      .then(setStats)
      .catch(() => {});
    // 实时 tail 开着时不要主动拉历史：tail 自己会把新消息追加进来，
    // 这里再 setMessages 一次会把「只显示新消息」的列表换成前 50 条历史
    if (topics[0] && !tailOn) loadMessages(topics[0], 0);
  };

  const runSim = () => {
    if (!cid) return;
    if (prodTopics.length === 0) {
      message.warning("先选至少一个主题");
      return;
    }
    const targets = [...prodTopics];
    setSimStarting(true);
    startSim(cid, buildSimRequest(simForm.count))
      .then((job) => {
        setSimJob(job);
        message.success(
          `已开始投递：${job.total} 条，目标 ${job.topics.length} 个主题`,
        );
        setSimTargets(targets);
      })
      .catch((e) => toastError("启动批量投递失败", e))
      .finally(() => setSimStarting(false));
  };

  const stopSimLoop = () => {
    if (simLoopToken.current) simLoopToken.current.stop = true;
  };

  // 循环发送：每轮投一个后台任务、轮询到结束、按终止条件决定是否进入下一轮。
  // 定时器完全在前端，页面卸载/刷新即中止。
  const runSimLoop = async () => {
    if (!cid) return;
    if (prodTopics.length === 0) {
      message.warning("先选至少一个主题");
      return;
    }
    const cfg = { ...simLoop };
    setSimTargets([...prodTopics]);
    const perRound = Math.max(1, simForm.count * prodTopics.length);
    const token = { stop: false };
    simLoopToken.current = token;
    let rounds = 0;
    let sent = 0;
    let failed = 0;
    let failStreak = 0;
    setSimLoopStat({
      running: true,
      rounds: 0,
      sent: 0,
      failed: 0,
      reason: "",
    });

    while (!token.stop) {
      // 本轮条数按剩余额度裁剪，避免最后一轮超发
      const countThisRound = Math.max(
        1,
        Math.min(
          simForm.count,
          Math.ceil((cfg.totalLimit - sent) / Math.max(1, prodTopics.length)),
        ),
      );
      let cur: SimJob;
      try {
        cur = await startSim(cid, buildSimRequest(countThisRound));
      } catch (e) {
        failStreak += 1;
        const msg = errText(e);
        if (failStreak >= cfg.failLimit) {
          setSimLoopStat({
            running: false,
            rounds,
            sent,
            failed,
            reason: `连续 ${failStreak} 轮启动失败：${msg}`,
          });
          simLoopToken.current = null;
          return;
        }
        setSimLoopStat({
          running: true,
          rounds,
          sent,
          failed,
          reason: `本轮启动失败（${msg}），${cfg.intervalSec}s 后重试`,
        });
        await new Promise((r) => setTimeout(r, cfg.intervalSec * 1000));
        continue;
      }
      setSimJob(cur);
      cur = await awaitSimTerminal(cid, cur.id, setSimJob);
      if (token.stop) await cancelSim(cid, cur.id).catch(() => undefined);

      rounds += 1;
      sent += cur.sent;
      failed += cur.failed;
      failStreak =
        cur.status === "error" || (cur.total > 0 && cur.failed >= cur.total)
          ? failStreak + 1
          : 0;

      let reason = "";
      if (token.stop) reason = "手动停止";
      else if (sent >= cfg.totalLimit)
        reason = `达到总量上限 ${cfg.totalLimit} 条`;
      else if (cfg.maxRounds > 0 && rounds >= cfg.maxRounds)
        reason = `达到轮次上限 ${cfg.maxRounds} 轮`;
      else if (failStreak >= cfg.failLimit)
        reason = `连续 ${failStreak} 轮投递失败`;

      if (reason) {
        setSimLoopStat({ running: false, rounds, sent, failed, reason });
        simLoopToken.current = null;
        message.info(`循环发送结束：${reason}`);
        return;
      }
      setSimLoopStat({
        running: true,
        rounds,
        sent,
        failed,
        reason: `下一轮将在 ${cfg.intervalSec}s 后开始`,
      });

      const until = Date.now() + cfg.intervalSec * 1000;
      while (Date.now() < until && !token.stop) {
        await new Promise((r) => setTimeout(r, 200));
      }
    }
    setSimLoopStat((s) => ({ ...s, running: false, reason: "手动停止" }));
    simLoopToken.current = null;
  };

  // 页面卸载时停掉前端定时器（后端正在跑的那一轮仍会自然结束）
  useEffect(() => {
    return () => {
      if (simLoopToken.current) simLoopToken.current.stop = true;
    };
  }, []);

  // 运行中经 SSE 推送进度；终态后流自动关闭
  useEffect(() => {
    if (!cid || !simJob || simJob.status !== "running") return;
    const close = openSimStream(cid, simJob.id, setSimJob);
    return close;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cid, simJob?.id, simJob?.status]);

  // 投递到终态后刷新一次左栏条数与消息列表
  useEffect(() => {
    if (!simJob || simJob.status === "running" || !cid) return;
    refreshAfterSim(simTargets);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [simJob?.id, simJob?.status]);

  useEffect(() => {
    if (tab === "cluster") loadOps();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, cid]);

  const saveBrokerCfg = (restore: boolean) => {
    if (!brokerEdit || !cid) return;
    alterBrokerConfigs(cid, brokerEdit.broker, [
      { name: brokerEdit.key, value: restore ? null : brokerNewValue },
    ])
      .then(() => {
        message.success(restore ? "已恢复默认值" : "配置已更新");
        setBrokerEdit(null);
        loadOps();
      })
      .catch((e) => toastError("修改 broker 配置失败", e));
  };

  const submitACL = () => {
    if (!cid) return;
    createACL(cid, aclForm)
      .then(() => {
        message.success("ACL 已创建");
        setAclOpen(false);
        loadOps();
      })
      .catch((e) => toastError("创建 ACL 失败（broker 需开启 authorizer）", e));
  };

  const removeACL = (row: ACLRule) => {
    if (!cid) return;
    deleteACL(cid, {
      principal: row.principal,
      host: row.host,
      resourceType: row.resourceType.toLowerCase() as
        "topic" | "group" | "cluster",
      resourceName:
        row.resourceType.toLowerCase() === "cluster" ? "" : row.resourceName,
      operation: row.operation.toLowerCase(),
      permission: row.permission.toLowerCase() as "allow" | "deny",
      pattern:
        row.pattern.toLowerCase() === "prefixed" ? "prefixed" : "literal",
    })
      .then(() => {
        message.success("ACL 已删除");
        loadOps();
      })
      .catch((e) => toastError("删除 ACL 失败", e));
  };

  useEffect(load, [cid]);

  // tail：SSE 实时推送。后端从「当前末尾」起消费，只推这一刻之后写入的消息，
  // 不再由前端定时轮询；断线由浏览器自动重连，重连瞬间补拉一次末尾避免漏消息。
  useEffect(() => {
    if (!tailOn || !selected || !cid || scanRes) return;
    const partition = partFilter === "all" ? undefined : Number(partFilter);
    const seen = new Set<string>();
    setMessages([]);
    const push = (list: KafkaMessage[]) => {
      const add = list.filter((m) => !seen.has(`${m.partition}-${m.offset}`));
      if (add.length === 0) return;
      add.forEach((m) => seen.add(`${m.partition}-${m.offset}`));
      setMessages((prev) => [...prev, ...add].slice(-500));
    };
    const es = new EventSource(messagesStreamUrl(cid, selected, partition));
    es.addEventListener("messages", (ev) => {
      try {
        push(JSON.parse((ev as MessageEvent).data) as KafkaMessage[]);
      } catch {
        // 半个帧/非法 JSON：跳过，等下一批
      }
    });
    es.addEventListener("error", () => {
      // readyState=CONNECTING 表示浏览器正在自动重连；期间补拉末尾，填补断线窗口
      listMessages(cid, selected, { offset: -1, limit: 100, partition })
        .then(push)
        .catch(() => undefined);
    });
    return () => es.close();
  }, [tailOn, selected, partFilter, scanRes, cid]);

  const loadMessages = (
    topic: string,
    off: number,
    extra: {
      timestamp?: number;
      /** undefined 走当前分区筛选，null 表示显式「全部」 */
      partition?: number | null;
      order?: "asc" | "desc";
      before?: number;
    } = {},
  ) => {
    const partition =
      extra.partition === undefined
        ? partFilter === "all"
          ? undefined
          : Number(partFilter)
        : (extra.partition ?? undefined);
    const order = extra.order ?? msgOrder;
    const before =
      extra.before ?? (order === "desc" ? descBefore : undefined);
    setScanRes(null);
    listMessages(cid, topic, {
      offset: off,
      limit: 50,
      timestamp: extra.timestamp,
      partition,
      order,
      before: before || undefined,
    })
      .then(setMessages)
      .catch((e) => toastError(e));
  };

  /** 正序 / 倒序切换：倒序时清掉游标重新取最新一页 */
  const toggleOrder = () => {
    const next = msgOrder === "asc" ? "desc" : "asc";
    setMsgOrder(next);
    setDescBefore(0);
    setOffset(0);
    // tail 只会往末尾追加新消息，倒序时先关掉
    if (next === "desc") setTailOn(false);
    if (!selected) return;
    loadMessages(selected, 0, { order: next, before: 0 });
  };

  // 倒序翻页：往更早一页，用当前列表最后一条的时间当游标
  const olderPage = () => {
    const last = messages[messages.length - 1];
    if (!last) return;
    setDescBefore(last.timestamp);
    loadMessages(selected, 0, { order: "desc", before: last.timestamp });
  };

  // 倒序回到最新一页
  const newestPage = () => {
    setDescBefore(0);
    loadMessages(selected, 0, { order: "desc", before: 0 });
  };

  // 时间跳转：让 broker 解析「该时间点之后的第一条」，比在前端翻页准
  const jumpToTime = () => {
    if (!selected || !tsJump) {
      message.warning("请选择时间点");
      return;
    }
    const ms = new Date(tsJump).getTime();
    if (Number.isNaN(ms)) {
      message.warning("时间格式不正确");
      return;
    }
    setOffset(0);
    // 倒序下「跳到该时间点」= 看这个时间点之前的最新一页
    if (msgOrder === "desc") {
      setDescBefore(ms);
      loadMessages(selected, 0, { order: "desc", before: ms });
      return;
    }
    loadMessages(selected, 0, { timestamp: ms });
  };

  // 服务端搜索：Kafka 没有索引，后端会顺序扫描并有上限，结果里带 scanned/truncated
  const runScan = () => {
    if (!selected) return;
    if (!scanQ.trim()) {
      message.warning("请输入搜索关键字");
      return;
    }
    setScanning(true);
    searchMessages(cid, {
      topic: selected,
      q: scanQ.trim(),
      field: scanField,
      limit: 200,
      maxScan: 5000,
    })
      .then((res) => {
        setScanRes(res);
        if (res.messages.length === 0) {
          message.info(`已扫描 ${res.scanned} 条，没有匹配`);
        } else if (res.truncated) {
          message.warning(
            `命中 ${res.messages.length} 条，扫描 ${res.scanned} 条后停止（达到上限）`,
          );
        } else {
          message.success(
            `命中 ${res.messages.length} 条，共扫描 ${res.scanned} 条`,
          );
        }
      })
      .catch((e) => toastError("搜索失败", e))
      .finally(() => setScanning(false));
  };

  // tail：从「目前最新」开始每 3 秒拉一次新消息，按 partition+offset 去重
  const openForward = (m: KafkaMessage) => {
    setFwd(m);
    setFwdTopic(selected);
    setFwdKey(m.key);
    setFwdValue(m.value);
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

  const submitForward = () => {
    if (!fwd || !fwdTopic.trim()) {
      message.warning("请选择目标主题");
      return;
    }
    produceMessage(cid, fwdTopic.trim(), fwdKey, fwdValue)
      .then(() => {
        message.success(`已转发到 ${fwdTopic}`);
        setFwd(null);
      })
      .catch((e) => toastError("转发失败", e));
  };

  const loadConfigs = (topic: string) => {
    getTopicConfigs(cid, topic)
      .then(setConfigs)
      .catch((e) => toastError("读取主题配置失败", e));
  };

  const selectTopic = (t: string) => {
    setSelected(t);
    setOffset(0);
    setFilter("");
    setScanQ("");
    setScanRes(null);
    setPartFilter("all");
    setTailOn(false);
    setDetailMsg(null);
    setToolsOpen(false);
    setTab("messages");
    loadMessages(t, 0);
    listPartitions(cid, t)
      .then(setPartitions)
      .catch((e) => toastError(e));
    loadConfigs(t);
  };

  const selectGroup = (g: string) => {
    setSelectedGroup(g);
    listGroupLags(cid, g)
      .then(setLags)
      .catch((e) => toastError(e));
  };

  /** 调试面板里换目标主题：只换目标，不收起工具面板也不切页签（selectTopic 会关面板） */
  /** 调试面板换主题（可多选）：右侧消息区跟第一个主题走，不收起工具面板 */
  const switchTopic = (list: string[]) => {
    setProdTopics(list);
    const t = list[0] ?? "";
    if (t === selected) return;
    setSelected(t);
    setOffset(0);
    setDescBefore(0);
    setDetailMsg(null);
    if (!t) return;
    loadMessages(t, 0, { before: 0 });
    listPartitions(cid, t)
      .then(setPartitions)
      .catch(() => {});
    loadConfigs(t);
  };

  const prevPage = () => {
    const off = Math.max(0, offset - 50);
    setOffset(off);
    loadMessages(selected, off);
  };

  const nextPage = () => {
    const off = offset + messages.length;
    setOffset(off);
    loadMessages(selected, off);
  };

  /** 发送：选了几个主题就各发一条（Key / Value 共用） */
  const produce = () => {
    if (prodTopics.length === 0) {
      message.warning("先选一个目标主题");
      return;
    }
    if (!prodValue.trim()) {
      message.warning("请输入消息内容");
      return;
    }
    Promise.all(
      prodTopics.map((t) => produceMessage(cid, t, prodKey, prodValue)),
    )
      .then(() => {
        message.success(
          prodTopics.length > 1
            ? `已发送到 ${prodTopics.length} 个主题`
            : "消息已发送",
        );
        setProdKey("");
        setProdValue("");
        loadMessages(prodTopics[0], 0);
        // 左栏的「N 条」也要跟着 +1，否则刚发完看着像没发出去
        getTopicStats(cid)
          .then(setStats)
          .catch(() => {});
      })
      .catch((e) => {
        toastError("发送失败", e);
      });
  };

  const submitCreateTopic = () => {
    const name = newTopic.trim();
    if (!name) {
      message.warning("请输入主题名");
      return;
    }
    createTopic(cid, name, newPartitions, newReplication)
      .then(() => {
        message.success(`主题 ${name} 已创建`);
        setCreateOpen(false);
        setNewTopic("");
        load();
        selectTopic(name);
      })
      .catch((e) => toastError("创建主题失败", e));
  };

  /** 删主题不可恢复：单个和批量都必须过一道确认，把主题名摆在眼前再点 */
  const confirmDeleteTopics = (names: string[], onOk: () => void) => {
    const shown = names.slice(0, 5);
    const rest = names.length - shown.length;
    modal.confirm({
      title:
        names.length > 1 ? `删除 ${names.length} 个主题？` : "删除这个主题？",
      icon: <Trash2 className="h-4 w-4 text-danger" />,
      okText: "删除",
      okType: "danger",
      cancelText: "取消",
      width: 420,
      content: (
        <div className="space-y-1.5 pt-1 text-xs">
          <div className="space-y-0.5 rounded-md border border-line-subtle bg-surface-raised/40 px-2 py-1.5">
            {shown.map((n) => (
              <div
                key={n}
                className="truncate font-mono text-content"
                title={n}
              >
                {n}
              </div>
            ))}
            {rest > 0 && (
              <div className="text-content-faint">…另有 {rest} 个</div>
            )}
          </div>
          <div className="text-content-faint">
            主题及其全部消息会从 broker
            永久删除，不可恢复；被订阅中的主题删除后消费者会报错
          </div>
        </div>
      ),
      onOk,
    });
  };

  const removeTopic = (name: string) => {
    deleteTopic(cid, name)
      .then(() => {
        message.success(`主题 ${name} 已删除`);
        if (selected === name) {
          setSelected("");
          setMessages([]);
          setPartitions([]);
          setConfigs([]);
        }
        load();
      })
      .catch((e) => toastError("删除主题失败", e));
  };

  const removeGroup = (g: string) => {
    deleteGroup(cid, g)
      .then(() => {
        message.success(`消费者组 ${g} 已删除`);
        if (selectedGroup === g) {
          setSelectedGroup("");
          setLags([]);
        }
        load();
      })
      .catch((e) => toastError("删除消费者组失败", e));
  };

  const runReset = (dryRun: boolean) => {
    if (!selectedGroup) return;
    if (resetStrategy === "timestamp") {
      const ms = new Date(resetTs).getTime();
      if (!resetTs || Number.isNaN(ms)) {
        message.warning("请选择时间点");
        return;
      }
      resetGroupOffsets(cid, {
        group: selectedGroup,
        topic: resetTopic || undefined,
        strategy: resetStrategy,
        timestamp: ms,
        dryRun,
      })
        .then((res) => handleResetResult(res, dryRun))
        .catch((e) => toastError(dryRun ? "预览失败" : "重置位点失败", e));
      return;
    }
    resetGroupOffsets(cid, {
      group: selectedGroup,
      topic: resetTopic || undefined,
      strategy: resetStrategy,
      offset: resetStrategy === "offset" ? resetOffset : undefined,
      dryRun,
    })
      .then((res) => handleResetResult(res, dryRun))
      .catch((e) => toastError(dryRun ? "预览失败" : "重置位点失败", e));
  };

  const handleResetResult = (res: OffsetResetResult[], dryRun: boolean) => {
    setResetPreview(res);
    if (dryRun) {
      message.info(`预览：将调整 ${res.length} 个分区`);
      return;
    }
    message.success(`已重置 ${res.length} 个分区`);
    setResetOpen(false);
    setResetPreview(null);
    listGroupLags(cid, selectedGroup)
      .then(setLags)
      .catch(() => undefined);
  };

  const openTrim = () => {
    const init: Record<string, number> = {};
    partitions.forEach((p) => {
      init[String(p.partition)] = 0;
    });
    setTrimOffsets(init);
    setTrimMode(partitions.length > 0 ? "offset" : "end");
    setTrimPreview(null);
    setTrimOpen(true);
  };

  const runTrim = (dryRun: boolean) => {
    if (!selected) return;
    deleteRecords(cid, {
      topic: selected,
      toEnd: trimMode === "end",
      upTo: trimMode === "offset" ? trimOffsets : undefined,
      dryRun,
    })
      .then((res) => {
        setTrimPreview(res);
        if (dryRun) {
          message.info(`预览：将删除 ${res.length} 个分区上的旧消息`);
          return;
        }
        message.success("删除完成");
        setTrimOpen(false);
        setTrimPreview(null);
        loadMessages(selected, 0);
        listPartitions(cid, selected)
          .then(setPartitions)
          .catch(() => undefined);
      })
      .catch((e) => toastError(dryRun ? "预览失败" : "删除消息失败", e));
  };

  const saveConfig = () => {
    if (!cfgEdit) return;
    alterTopicConfigs(cid, selected, [
      { name: cfgEdit.key, value: cfgEdit.value === "" ? null : cfgEdit.value },
    ])
      .then(() => {
        message.success(`已更新 ${cfgEdit.key}`);
        setCfgEdit(null);
        loadConfigs(selected);
      })
      .catch((e) => toastError("修改配置失败", e));
  };

  const submitPartitions = () => {
    const cur = partitions.length;
    if (partTotal <= cur) {
      message.warning(`当前已有 ${cur} 个分区，只能增加`);
      return;
    }
    increasePartitions(cid, selected, partTotal)
      .then(() => {
        message.success(`已扩到 ${partTotal} 个分区`);
        setPartOpen(false);
        listPartitions(cid, selected)
          .then(setPartitions)
          .catch(() => undefined);
        load();
      })
      .catch((e) => toastError("增加分区失败", e));
  };

  const exportMessages = () => {
    const blob = new Blob([JSON.stringify(messages, null, 2)], {
      type: "application/json",
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${selected || "kafka"}-${Date.now()}.json`;
    a.click();
    URL.revokeObjectURL(url);
  };

  // 位点导出成 CSV：topic,partition,offset,lag —— 可直接改 offset 后导回
  const exportOffsetsCsv = () => {
    if (!selectedGroup || lags.length === 0) {
      message.warning("该组没有已提交的位点");
      return;
    }
    const lines = ["topic,partition,offset,lag"];
    lags.forEach((l) =>
      lines.push([l.topic, l.partition, l.offset, l.lag].join(",")),
    );
    const blob = new Blob([lines.join("\n")], {
      type: "text/csv;charset=utf-8",
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${selectedGroup}-offsets.csv`;
    a.click();
    URL.revokeObjectURL(url);
  };

  // 解析导入文本：支持 CSV（逗号/制表符）与「topic-partition,offset」两种写法
  const parseImportRows = () => {
    const rows: { topic: string; partition: number; offset: number }[] = [];
    const bad: string[] = [];
    importText
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter((l) => l && !/^topic\b/i.test(l) && !l.startsWith("#"))
      .forEach((line) => {
        const cells = line.split(/[,\t]/).map((c) => c.trim());
        if (cells.length >= 3) {
          const p = Number(cells[1]);
          const o = Number(cells[2]);
          if (cells[0] && Number.isInteger(p) && Number.isFinite(o)) {
            rows.push({ topic: cells[0], partition: p, offset: o });
            return;
          }
        }
        // topic-partition,offset
        const m = line.match(/^(.+)-(\d+)\s*[,\t]\s*(-?\d+)$/);
        if (m) {
          rows.push({
            topic: m[1],
            partition: Number(m[2]),
            offset: Number(m[3]),
          });
          return;
        }
        bad.push(line);
      });
    return { rows, bad };
  };

  const runImport = (dryRun: boolean) => {
    if (!selectedGroup) return;
    const { rows, bad } = parseImportRows();
    if (bad.length > 0) {
      message.error(
        `有 ${bad.length} 行无法解析，例如：${bad[0].slice(0, 40)}`,
      );
      return;
    }
    if (rows.length === 0) {
      message.warning("没有可导入的行");
      return;
    }
    importGroupOffsets(cid, { group: selectedGroup, rows, dryRun })
      .then((res) => {
        setImportPreview(res);
        if (dryRun) {
          message.info(`预览：将更新 ${res.length} 个分区位点`);
          return;
        }
        message.success(`已导入 ${res.length} 个分区位点`);
        setImportOpen(false);
        setImportPreview(null);
        listGroupLags(cid, selectedGroup)
          .then(setLags)
          .catch(() => undefined);
      })
      .catch((e) => toastError(dryRun ? "校验失败" : "导入失败", e));
  };

  const runClean = () => {
    cleanEmptyGroups(cid, false)
      .then((res) => {
        const n = res.groups?.length ?? 0;
        if (res.error) {
          message.warning(`已清理 ${n} 个空组，但存在问题：${res.error}`);
        } else {
          message.success(`已清理 ${n} 个空组`);
        }
        setCleanOpen(false);
        setCleanList([]);
        load();
      })
      .catch((e) => toastError("清理空组失败", e));
  };

  const visibleMessages = useMemo(() => {
    // 服务端搜索有结果时直接展示搜索结果，本批过滤仍然可用
    const base = scanRes ? scanRes.messages : messages;
    const q = filter.trim().toLowerCase();
    if (!q) return base;
    return base.filter((m) => {
      const hay = [
        m.key,
        m.value,
        String(m.partition),
        String(m.offset),
        ...(m.headers ?? []).flatMap((h) => [h.key, h.value]),
      ]
        .join("\n")
        .toLowerCase();
      return hay.includes(q);
    });
  }, [messages, filter, scanRes]);

  const shownConfigs = useMemo(
    () =>
      showAllConfigs ? configs : configs.filter((c) => c.source !== "默认值"),
    [configs, showAllConfigs],
  );

  // 内部主题（__consumer_offsets 之类）默认不显示，避免污染列表
  const shownTopics = useMemo(
    () =>
      showInternal
        ? topics
        : topics.filter((t) => !t.internal && !t.name.startsWith("__")),
    [topics, showInternal],
  );

  /** 调试面板当前目标主题的元信息（分区数等），用于在下拉旁给一行摘要 */
  const selectedTopic = useMemo(
    () => topics.find((t) => t.name === selected),
    [topics, selected],
  );

  const statOf = useMemo(() => {
    const map = new Map<string, TopicStat>();
    stats.forEach((s) => map.set(s.topic, s));
    return map;
  }, [stats]);

  // 空态/离线态放在全部 hook 之后：conn 从 undefined 变可用时 hook 数量不能变，
  // 否则 React 抛 #310（Rendered more hooks than during the previous render）整页白屏。
  if (!connId || !conn) {
    return (
      <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>
    );
  }

  if (offline) {
    return (
      <div className="flex h-full flex-col">
        <ConnBar conn={conn} />
        <ConnOffline onRetry={load} />
      </div>
    );
  }

  const showCluster = tab === "cluster";
  const showClients = tab === "clients";

  return (
    <div className="flex h-full flex-col">
      <ConnBar
        conn={conn}
        extra={
          <Button
            size="small"
            icon={
              loadingMeta ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <RefreshCw className="h-3.5 w-3.5" />
              )
            }
            onClick={load}
          >
            刷新
          </Button>
        }
      />

      <div className="flex min-h-0 flex-1">
        <ResizableAside defaultWidth={288} persistKey="omni.pane.kafka">
          {metaError && (
            <div className="m-2 rounded-md border border-danger/35 bg-danger/5 p-2 text-[11px] leading-4 text-danger">
              <div className="mb-1 flex items-start gap-1">
                <AlertCircle className="mt-px h-3 w-3 shrink-0" />
                <span className="break-all whitespace-pre-wrap">
                  {metaError}
                </span>
              </div>
              <button
                type="button"
                onClick={load}
                className="cursor-pointer rounded border border-danger/40 px-1.5 py-0.5 text-[11px] hover:bg-danger/10"
              >
                重试
              </button>
            </div>
          )}
          <div className="group flex items-center gap-1.5 px-3 py-2 text-xs text-content-muted">
            <ListTree className="h-3.5 w-3.5" /> 主题（{shownTopics.length}）
            {loadingMeta && (
              <Loader2 className="h-3 w-3 animate-spin text-content-faint" />
            )}
            <button
              type="button"
              title="新建主题"
              onClick={() => setCreateOpen(true)}
              className="ml-auto cursor-pointer rounded p-0.5 text-content-faint hover:bg-surface-raised hover:text-primary"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>
          <div className="flex items-center gap-2 px-3 pb-1.5 text-[11px] text-content-faint">
            <label className="flex cursor-pointer items-center gap-1 whitespace-nowrap">
              <input
                type="checkbox"
                checked={showInternal}
                onChange={(e) => setShowInternal(e.target.checked)}
              />
              内部主题
            </label>
            <label className="flex cursor-pointer items-center gap-1 whitespace-nowrap">
              <input
                type="checkbox"
                checked={batchMode}
                onChange={(e) => {
                  setBatchMode(e.target.checked);
                  setPicked([]);
                }}
              />
              批量
            </label>
          </div>
          {batchMode && (
            <div className="flex items-center gap-1.5 px-3 pb-1.5 text-[11px] text-content-faint">
              <button
                type="button"
                onClick={() =>
                  setPicked(
                    shownTopics.length === picked.length
                      ? []
                      : shownTopics.map((t) => t.name),
                  )
                }
                className="cursor-pointer whitespace-nowrap rounded border border-line px-1.5 py-0.5 hover:text-content"
              >
                {shownTopics.length === picked.length ? "取消全选" : "全选"}
              </button>
              <button
                type="button"
                disabled={picked.length === 0}
                onClick={() => {
                  const names = [...picked];
                  confirmDeleteTopics(names, () => {
                    batchDeleteTopics(connId, names)
                      .then((res) => {
                        const n = res.deleted?.length ?? 0;
                        const fail = Object.keys(res.failed ?? {});
                        if (fail.length) {
                          message.warning(
                            `已删除 ${n} 个，失败 ${fail.length} 个：${fail.slice(0, 3).join(", ")}`,
                          );
                        } else {
                          message.success(`已删除 ${n} 个主题`);
                        }
                        setPicked([]);
                        setBatchMode(false);
                        load();
                      })
                      .catch((e) => toastError("批量删除失败", e));
                  });
                }}
                className={`whitespace-nowrap rounded border px-1.5 py-0.5 ${
                  picked.length
                    ? "border-danger/40 text-danger hover:bg-danger/10"
                    : "cursor-not-allowed border-line text-content-faint"
                }`}
              >
                删除选中（{picked.length}）
              </button>
            </div>
          )}
          {shownTopics.map((t) => (
            <div
              key={t.name}
              className={`group flex items-center gap-2 px-3 py-1.5 text-sm transition-colors ${
                selected === t.name
                  ? "bg-primary/15 text-primary"
                  : "text-content hover:bg-surface-raised"
              }`}
            >
              {batchMode && (
                <input
                  type="checkbox"
                  checked={picked.includes(t.name)}
                  onChange={(e) =>
                    setPicked((prev) =>
                      e.target.checked
                        ? [...prev, t.name]
                        : prev.filter((x) => x !== t.name),
                    )
                  }
                />
              )}
              <button
                type="button"
                onClick={() => selectTopic(t.name)}
                className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
              >
                <span className="truncate">{t.name}</span>
                {statOf.get(t.name) && (
                  <span className="shrink-0 text-[11px] text-content-faint">
                    {statOf.get(t.name)!.messages.toLocaleString()} 条
                  </span>
                )}
                <span className="ml-auto shrink-0 text-xs text-content-faint">
                  {t.partitions} 分区
                </span>
              </button>
              <button
                type="button"
                title="删除主题"
                onClick={() =>
                  confirmDeleteTopics([t.name], () => removeTopic(t.name))
                }
                className="cursor-pointer rounded p-0.5 text-content-faint opacity-0 transition-opacity group-hover:opacity-100 hover:bg-danger/10 hover:text-danger"
              >
                <Trash2 className="h-3.5 w-3.5" />
              </button>
            </div>
          ))}
          {!loadingMeta && shownTopics.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">
              {topics.length > 0
                ? "仅剩内部主题，可勾选上方「内部主题」查看"
                : "暂无主题，点右上角 + 新建"}
            </div>
          )}

          <div className="mt-4 flex items-center gap-1.5 border-t border-line px-3 py-2 text-xs text-content-muted">
            <Users className="h-3.5 w-3.5" /> 消费者组（{groups.length}）
          </div>
          {groups.map((g) => (
            <div
              key={g}
              className={`group flex items-center gap-2 px-3 py-1 text-sm transition-colors ${
                selectedGroup === g
                  ? "bg-primary/15 text-primary"
                  : "text-content-secondary hover:bg-surface-raised"
              }`}
            >
              <button
                type="button"
                onClick={() => selectGroup(g)}
                className="min-w-0 flex-1 cursor-pointer truncate text-left"
              >
                {g}
              </button>
              <Popconfirm
                title={`删除消费者组 ${g}`}
                description="会一并删除该组已提交的位点；组内仍有活跃消费者时会被 broker 拒绝。"
                okText="删除"
                okButtonProps={{ danger: true }}
                cancelText="取消"
                onConfirm={() => removeGroup(g)}
              >
                <button
                  type="button"
                  title="删除消费者组"
                  className="cursor-pointer rounded p-0.5 text-content-faint opacity-0 transition-opacity group-hover:opacity-100 hover:bg-danger/10 hover:text-danger"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </Popconfirm>
            </div>
          ))}

          {/* 连接级视图入口：点击后右侧主区以列表/表格展示 */}
          <div className="mt-4 space-y-1 border-t border-line px-3 py-2">
            <button
              type="button"
              onClick={() => {
                setToolsOpen(false);
                setTab("cluster");
              }}
              className={`flex w-full items-center gap-1.5 rounded px-1 py-1 text-xs transition-colors ${
                tab === "cluster"
                  ? "bg-primary/15 text-primary"
                  : "text-content-muted hover:bg-surface-raised hover:text-content"
              }`}
            >
              <Server className="h-3.5 w-3.5" /> 集群概览
            </button>
            <button
              type="button"
              onClick={() => {
                setToolsOpen(false);
                setTab("clients");
              }}
              className={`flex w-full items-center gap-1.5 rounded px-1 py-1 text-xs transition-colors ${
                tab === "clients"
                  ? "bg-primary/15 text-primary"
                  : "text-content-muted hover:bg-surface-raised hover:text-content"
              }`}
            >
              <MonitorSmartphone className="h-3.5 w-3.5" /> 客户端
            </button>
            <button
              type="button"
              onClick={() => {
                setToolsOpen(false);
                setTab("schema");
                loadSchema();
              }}
              className={`flex w-full items-center gap-1.5 rounded px-1 py-1 text-xs transition-colors ${
                tab === "schema"
                  ? "bg-primary/15 text-primary"
                  : "text-content-muted hover:bg-surface-raised hover:text-content"
              }`}
            >
              <ListTree className="h-3.5 w-3.5" /> Schema Registry
            </button>
          </div>

          <div className="mt-4 border-t border-line px-3 py-2">
            <button
              type="button"
              onClick={() => {
                // 打开调试工具时收拢高级区，回到最常用的「发送一条」
                if (!toolsOpen) setAdvOpen(false);
                setToolsOpen((o) => !o);
              }}
              className={`flex w-full items-center gap-1.5 rounded px-1 py-1 text-xs transition-colors ${
                toolsOpen
                  ? "bg-primary/15 text-primary"
                  : "text-content-muted hover:bg-surface-raised hover:text-content"
              }`}
            >
              <Wrench className="h-3.5 w-3.5" /> 调试工具
            </button>
          </div>

          {selectedGroup && (
            <div className="mt-2 border-t border-line px-3 py-2">
              <div className="mb-1 flex items-center gap-1.5 text-xs text-content-muted">
                {selectedGroup} 消费位点
                <button
                  type="button"
                  onClick={() => {
                    setResetTopic("");
                    setResetStrategy("latest");
                    setResetPreview(null);
                    setResetOpen(true);
                  }}
                  className="ml-auto flex cursor-pointer items-center gap-1 rounded border border-line px-1.5 py-0.5 text-[11px] text-content-secondary hover:border-primary/40 hover:text-primary"
                >
                  <RotateCcw className="h-3 w-3" /> 重置位点
                </button>
              </div>
              <div className="mb-1 flex gap-1">
                <button
                  type="button"
                  onClick={exportOffsetsCsv}
                  className="flex-1 cursor-pointer rounded border border-line px-1.5 py-0.5 text-[11px] text-content-secondary hover:border-primary/40 hover:text-primary"
                >
                  导出 CSV
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setImportText("");
                    setImportPreview(null);
                    setImportOpen(true);
                  }}
                  className="flex-1 cursor-pointer rounded border border-line px-1.5 py-0.5 text-[11px] text-content-secondary hover:border-primary/40 hover:text-primary"
                >
                  导入 CSV
                </button>
              </div>
              {lags.length === 0 && (
                <div className="py-1 text-[11px] text-content-faint">
                  该组没有已提交的位点
                </div>
              )}
              {lags.map((l) => (
                <div
                  key={l.topic + l.partition}
                  className="flex items-center gap-2 py-0.5 font-mono text-xs text-content-secondary"
                >
                  <span className="truncate">
                    {l.topic}-{l.partition}
                  </span>
                  <span className="ml-auto shrink-0">offset={l.offset}</span>
                  <span
                    className={`shrink-0 ${l.lag > 0 ? "text-warning" : "text-success"}`}
                  >
                    lag={l.lag}
                  </span>
                </div>
              ))}
            </div>
          )}
        </ResizableAside>

        <div className="flex min-w-0 flex-1 flex-col">
          {/* Tab 栏：仅在选中主题且处于主题级视图时展示 */}
          {selected &&
            (tab === "messages" ||
              tab === "partitions" ||
              tab === "configs") && (
            <div className="flex items-center gap-1 border-b border-line px-3 py-1.5">
              {(
                ["messages", "partitions", "configs"] as Tab[]
              ).map((t) => (
                <button
                  key={t}
                  type="button"
                  onClick={() => {
                    setTab(t);
                    if (t === "configs" && selected) loadConfigs(selected);
                  }}
                  className={`cursor-pointer rounded px-2 py-0.5 text-xs transition-colors ${
                    tab === t
                      ? "bg-primary/15 text-primary"
                      : "text-content-muted hover:bg-surface-raised"
                  }`}
                >
                  {TAB_LABEL[t]}
                </button>
              ))}
            </div>
          )}

          <div className="min-h-0 flex-1 overflow-auto p-3">
            {!selected &&
              !showCluster &&
              !showClients &&
              !toolsOpen &&
              tab !== "schema" && (
                <div className="flex h-full items-center justify-center text-sm text-content-faint">
                  从左侧选择主题
                </div>
              )}

            {selected && !toolsOpen && tab === "messages" && (
              <div className="flex h-full flex-col">
                {/* 第一行：定位 / 顺序 / 分区 / 时间跳转 / tail / Hex */}
                <div className="mb-2 flex flex-wrap items-center gap-2 text-xs text-content-muted">
                  <span className="font-mono text-content">{selected}</span>
                  <span>起始 offset</span>
                  <Input
                    value={String(offset)}
                    onChange={(e) => setOffset(Number(e.target.value))}
                    disabled={msgOrder === "desc"}
                    style={{ width: 90 }}
                  />
                  <Button
                    size="small"
                    variant="outlined"
                    disabled={msgOrder === "desc"}
                    onClick={() => loadMessages(selected, offset)}
                  >
                    定位
                  </Button>
                  <div className="flex items-center gap-1">
                    <Button
                      size="small"
                      variant={msgOrder === "asc" ? "solid" : "outlined"}
                      onClick={() => msgOrder !== "asc" && toggleOrder()}
                    >
                      正序
                    </Button>
                    <Button
                      size="small"
                      variant={msgOrder === "desc" ? "solid" : "outlined"}
                      onClick={() => msgOrder !== "desc" && toggleOrder()}
                    >
                      倒序
                    </Button>
                  </div>
                  <span>分区</span>
                  <Select
                    size="small"
                    value={partFilter}
                    onChange={(v) => {
                      setPartFilter(v);
                      if (!selected) return;
                      setOffset(0);
                      setDescBefore(0);
                      loadMessages(selected, 0, {
                        partition: v === "all" ? null : Number(v),
                        before: 0,
                      });
                    }}
                    style={{ width: 110 }}
                    options={[
                      { value: "all", label: "全部" },
                      ...Array.from(
                        { length: Math.max(partitions.length, 1) },
                        (_, i) => ({
                          value: String(i),
                          label: `分区 ${i}`,
                        }),
                      ),
                    ]}
                  />
                  <Input
                    type="datetime-local"
                    size="small"
                    value={tsJump}
                    onChange={(e) => setTsJump(e.target.value)}
                    style={{ width: 200 }}
                  />
                  <Button size="small" variant="outlined" onClick={jumpToTime}>
                    跳到时间点
                  </Button>
                  <Button
                    size="small"
                    variant={tailOn ? "solid" : "outlined"}
                    title={
                      msgOrder === "desc"
                        ? "实时接收会切回正序（新消息只能从末尾往后追加）"
                        : undefined
                    }
                    onClick={() => {
                      if (tailOn) {
                        setTailOn(false);
                        return;
                      }
                      // 倒序是「从最新往回翻」，和只追加新消息的 tail 语义冲突：
                      // 直接开 tail 会什么都看不见，所以顺手切回正序。
                      // 这里不主动 loadMessages：tail 启动时会自己清空并拉基线，
                      // 否则异步返回的历史数据会把 tail 列表盖回去。
                      if (msgOrder === "desc") {
                        setMsgOrder("asc");
                        setDescBefore(0);
                        setOffset(0);
                      }
                      setTailOn(true);
                    }}
                  >
                    {tailOn ? "停止 tail" : "实时 tail"}
                  </Button>
                  <Button
                    size="small"
                    variant={hexView ? "solid" : "outlined"}
                    onClick={() => setHexView(!hexView)}
                  >
                    Hex
                  </Button>
                </div>

                {/* 第二行：服务端搜索 / 本批过滤 / 导出 */}
                <div className="mb-2 flex flex-wrap items-center gap-2 text-xs text-content-muted">
                  <Select
                    size="small"
                    value={scanField}
                    onChange={setScanField}
                    style={{ width: 100 }}
                    options={[
                      { value: "any", label: "任意字段" },
                      { value: "key", label: "Key" },
                      { value: "value", label: "Value" },
                      { value: "header", label: "Header" },
                    ]}
                  />
                  <Input
                    value={scanQ}
                    onChange={(e) => setScanQ(e.target.value)}
                    onPressEnter={runScan}
                    placeholder="搜索整个主题（服务端扫描，最多 5000 条）"
                    allowClear
                    style={{ width: 300 }}
                  />
                  <Button
                    size="small"
                    variant="outlined"
                    onClick={runScan}
                    disabled={scanning}
                  >
                    {scanning ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Search className="h-3.5 w-3.5" />
                    )}
                    搜索
                  </Button>
                  <Input
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                    placeholder="本批过滤"
                    allowClear
                    style={{ width: 160 }}
                  />
                  <div className="ml-auto flex gap-1">
                    <Button
                      size="small"
                      variant="outlined"
                      onClick={exportMessages}
                      disabled={messages.length === 0}
                    >
                      导出
                    </Button>
                    <Button
                      size="small"
                      variant="outlined"
                      danger
                      onClick={openTrim}
                    >
                      删除消息
                    </Button>
                  </div>
                </div>

                {scanRes && (
                  <div className="mb-2 flex flex-wrap items-center gap-2 rounded-md border border-primary/30 bg-primary-subtle px-2 py-1 text-[11px] text-primary">
                    <span>
                      服务端搜索「{scanQ}」：命中 {scanRes.messages.length}{" "}
                      条，已扫描 {scanRes.scanned} 条
                      {scanRes.truncated ? "（达到上限提前停止）" : ""}
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setScanRes(null);
                        loadMessages(selected, 0);
                      }}
                      className="ml-auto cursor-pointer rounded border border-primary/40 px-1.5 py-0.5"
                    >
                      返回浏览
                    </button>
                  </div>
                )}
                {tailOn && (
                  <div className="mb-2 text-[11px] text-success">
                    实时 tail 中：SSE 推送新消息，最多保留 500 条
                  </div>
                )}
                {filter && (
                  <div className="mb-2 text-[11px] text-content-faint">
                    当前批次 {messages.length} 条，命中 {visibleMessages.length}{" "}
                    条（过滤只作用于已加载的批次）
                  </div>
                )}
                <div className="relative mt-1 flex min-h-0 flex-1 gap-3">
                  <div className="flex min-w-0 flex-1 flex-col">
                    <div className="min-h-0 flex-1 overflow-auto">
                    <table className="w-full border-collapse text-xs">
                      <thead className="sticky top-0 z-10 bg-surface-panel">
                        <tr className="text-content-faint">
                          <th className="border-b border-line px-2 py-1.5 text-right font-normal">分区</th>
                          <th className="border-b border-line px-2 py-1.5 text-right font-normal">Offset</th>
                          <th className="border-b border-line px-2 py-1.5 text-left font-normal">时间</th>
                          <th className="border-b border-line px-2 py-1.5 text-left font-normal">Key</th>
                          <th className="border-b border-line px-2 py-1.5 text-left font-normal">Value</th>
                          <th className="border-b border-line px-2 py-1.5 text-right font-normal">大小</th>
                          <th className="sticky right-0 w-[76px] whitespace-nowrap border-b border-l border-line bg-surface-panel px-2 py-1.5 text-center font-normal">操作</th>
                        </tr>
                      </thead>
                      <tbody>
                        {visibleMessages.map((m) => {
                          const sel =
                            detailMsg &&
                            `${m.partition}-${m.offset}` === `${detailMsg.partition}-${detailMsg.offset}`;
                          const value = m.value ?? "";
                          const prettyValue = pretty(value).replace(/\s+/g, " ");
                          return (
                            <tr
                              key={`${m.partition}-${m.offset}`}
                              onClick={() => setDetailMsg(m)}
                              className={`group cursor-pointer border-b border-line-subtle text-content hover:bg-surface-raised ${
                                sel ? "kafka-msg-row-selected" : ""
                              }`}
                            >
                              <td className="px-2 py-1 text-right font-mono">{m.partition}</td>
                              <td className="px-2 py-1 text-right font-mono">{m.offset}</td>
                              <td className="px-2 py-1 font-mono">{fmtTime(m.timestamp)}</td>
                              <td className="max-w-[160px] truncate px-2 py-1 font-mono text-primary-light" title={m.key || "—"}>
                                {m.key || "—"}
                              </td>
                              <td className="max-w-[220px] truncate px-2 py-1 font-mono text-content" title={pretty(value)}>
                                {prettyValue}
                              </td>
                              <td className="px-2 py-1 text-right font-mono text-content-faint">
                                {new TextEncoder().encode(value).length} B
                              </td>
                              <td
                                className="sticky right-0 w-[76px] border-l border-line-subtle bg-surface-panel px-2 py-1 text-center shadow-[-10px_0_10px_-10px_rgba(0,0,0,0.5)] group-hover:bg-surface-raised"
                                onClick={(e) => e.stopPropagation()}
                              >
                                <span className="inline-flex items-center justify-center gap-1">
                                  <button
                                    type="button"
                                    onClick={() => copyText(value, "Value")}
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
                      </tbody>
                    </table>
                    {messages.length > 0 && visibleMessages.length === 0 && (
                      <div className="py-6 text-center text-xs text-content-faint">
                        没有命中过滤条件的消息
                      </div>
                    )}
                    {tailOn && !filter && visibleMessages.length === 0 && (
                      <div className="py-6 text-center text-xs text-content-faint">
                        实时接收中：等待新消息写入（SSE 推送）
                      </div>
                    )}
                    {messages.length === 0 && !tailOn && !scanRes && (
                      <div className="py-6 text-center text-xs text-content-faint">
                        该起点之后没有可读消息（可用「跳到时间点」或「实时
                        tail」继续观察）
                      </div>
                    )}
                    </div>
                    {messages.length > 0 && (
                      <div className="mt-2 flex shrink-0 flex-wrap items-center gap-2 border-t border-line bg-surface-panel px-3 py-1.5 text-xs text-content-muted">
                        <span className="shrink-0 whitespace-nowrap tabular-nums">
                          共 {messages.length} 条
                        </span>
                        <div className="ml-auto flex gap-1">
                          {msgOrder === "desc" ? (
                            <>
                              <Button
                                size="small"
                                variant="outlined"
                                disabled={messages.length < 50 || !!scanRes}
                                title="取比本页更早的 50 条"
                                onClick={olderPage}
                              >
                                更早
                              </Button>
                              <Button
                                size="small"
                                variant="outlined"
                                disabled={descBefore === 0 || !!scanRes}
                                title="回到最新的一页"
                                onClick={newestPage}
                              >
                                最新
                              </Button>
                            </>
                          ) : (
                            <>
                              <Button
                                size="small"
                                variant="outlined"
                                disabled={offset === 0 || tailOn || !!scanRes}
                                onClick={prevPage}
                              >
                                上一页
                              </Button>
                              <Button
                                size="small"
                                variant="outlined"
                                disabled={tailOn || !!scanRes}
                                onClick={nextPage}
                              >
                                下一页
                              </Button>
                            </>
                          )}
                        </div>
                      </div>
                    )}
                  </div>

                  {detailMsg && (
                    <aside className="absolute right-0 top-0 h-full w-[360px] overflow-auto border-l border-line bg-surface-panel pl-3 shadow-[-10px_0_16px_-10px_rgba(0,0,0,0.35)]">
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
                          <span className="text-content-faint">分区</span>
                          <span className="font-mono">
                            {detailMsg.partition}
                          </span>
                          <span className="text-content-faint">Offset</span>
                          <span className="font-mono">{detailMsg.offset}</span>
                          <span className="text-content-faint">时间</span>
                          <span className="font-mono">
                            {fmtTime(detailMsg.timestamp)}
                          </span>
                          <span className="text-content-faint">大小</span>
                          <span className="font-mono">
                            {new TextEncoder().encode(detailMsg.value).length} B
                          </span>
                          <span className="text-content-faint">Key</span>
                          <span className="break-all font-mono text-primary-light">
                            {detailMsg.key || "—"}
                          </span>
                        </div>

                        <div>
                          <div className="mb-1 text-content-faint">
                            Headers
                            {detailMsg.headers &&
                              detailMsg.headers.length > 0 && (
                                <span>（{detailMsg.headers.length}）</span>
                              )}
                          </div>
                          {detailMsg.headers &&
                          detailMsg.headers.length > 0 ? (
                            <table className="w-full text-[11px]">
                              <thead>
                                <tr className="text-content-faint">
                                  <th className="w-[40%] text-left font-normal">
                                    Key
                                  </th>
                                  <th className="text-left font-normal">Value</th>
                                </tr>
                              </thead>
                              <tbody>
                                {detailMsg.headers.map((h, hi) => (
                                  <tr
                                    key={hi}
                                    className="border-t border-line-subtle"
                                  >
                                    <td className="break-all py-1 pr-2 font-mono text-primary-light">
                                      {h.key}
                                    </td>
                                    <td className="break-all py-1 font-mono text-content">
                                      {h.value || "—"}
                                    </td>
                                  </tr>
                                ))}
                              </tbody>
                            </table>
                          ) : (
                            <div className="text-[11px] text-content-faint">
                              （无 Header）
                            </div>
                          )}
                        </div>

                        <div>
                          <div className="mb-1 flex items-center">
                            <span className="text-content-faint">Value</span>
                            <button
                              type="button"
                              onClick={() => copyText(detailMsg.value, "Value")}
                              className="ml-auto cursor-pointer rounded border border-line px-1.5 py-0.5 text-[11px] hover:border-primary/40 hover:text-primary"
                            >
                              复制 Value
                            </button>
                          </div>
                          <pre className="max-h-[320px] overflow-auto whitespace-pre-wrap break-all rounded border border-line-subtle bg-surface-panel p-2 font-mono text-content">
                            {hexView
                              ? hexDump(detailMsg.value)
                              : pretty(detailMsg.value)}
                          </pre>
                        </div>

                        <div className="flex gap-1">
                          <Button
                            size="small"
                            variant="outlined"
                            onClick={() => copyText(detailMsg.key, "Key")}
                          >
                            复制 Key
                          </Button>
                          <Button
                            size="small"
                            variant="outlined"
                            onClick={() => openForward(detailMsg)}
                          >
                            转发
                          </Button>
                        </div>
                      </div>
                    </aside>
                  )}
                </div>
              </div>
            )}

            {selected && !toolsOpen && tab === "partitions" && (
              <div className="space-y-2">
                <div className="flex items-center gap-2 text-xs text-content-muted">
                  <span>共 {partitions.length} 个分区</span>
                  <Button
                    size="small"
                    variant="outlined"
                    className="ml-auto"
                    onClick={() => {
                      reassignPartitions(connId, {
                        topic: selected,
                        dryRun: true,
                      })
                        .then((res) => {
                          setReassignPlan(res.assignments ?? []);
                          setReassignOpen(true);
                        })
                        .catch((e) => toastError("生成重分配计划失败", e));
                    }}
                  >
                    重分配副本
                  </Button>
                  <Button
                    size="small"
                    variant="outlined"
                    onClick={() => {
                      electLeaders(connId, { topic: selected, preferred: true })
                        .then((res) => {
                          if (res.error) {
                            message.warning(`部分分区选举失败：${res.error}`);
                          } else {
                            message.success(
                              `已对 ${res.partitions?.length ?? 0} 个分区触发首选 leader 选举`,
                            );
                          }
                          listPartitions(connId, selected)
                            .then(setPartitions)
                            .catch(() => undefined);
                        })
                        .catch((e) => toastError("leader 选举失败", e));
                    }}
                  >
                    首选 leader 选举
                  </Button>
                  <Button
                    size="small"
                    variant="outlined"
                    onClick={() => {
                      setPartTotal(partitions.length + 1);
                      setPartOpen(true);
                    }}
                  >
                    增加分区
                  </Button>
                </div>
                <Table
                  size="small"
                  rowKey="partition"
                  dataSource={partitions}
                  pagination={false}
                  scroll={{ x: "max-content" }}
                  columns={[
                    {
                      title: "分区",
                      dataIndex: "partition",
                      width: 80,
                      align: "right",
                      sorter: (a, b) => a.partition - b.partition,
                      defaultSortOrder: "ascend",
                    },
                    { title: "Leader", dataIndex: "leader", width: 90 },
                    {
                      title: "Replicas",
                      dataIndex: "replicas",
                      render: (v: number[]) => v.join(", "),
                    },
                    {
                      title: "ISR",
                      dataIndex: "isr",
                      render: (v: number[]) => v.join(", "),
                    },
                    {
                      title: "末尾 Offset",
                      dataIndex: "endOffset",
                      align: "right",
                      width: 120,
                      sorter: (a, b) => a.endOffset - b.endOffset,
                    },
                  ]}
                />
              </div>
            )}

            {toolsOpen && (
              <div className="space-y-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs font-medium text-content">
                    发送消息
                  </span>
                  <span className="text-[11px] text-content-faint">
                    主题 / Key / Value 与「高级」批量投递共用同一份输入
                  </span>
                </div>

                <div className="max-w-3xl space-y-2.5 rounded-lg border border-line-subtle bg-surface-panel p-3">
                  <div className="grid grid-cols-1 gap-2.5 md:grid-cols-[minmax(0,1fr)_240px]">
                    <div>
                      <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                        目标主题
                        <span className="text-danger">*</span>
                        <span className="text-[10px] text-content-faint">
                          {prodTopics.length > 1
                            ? `已选 ${prodTopics.length} 个主题`
                            : selectedTopic
                              ? `${selectedTopic.internal ? "内部主题 · " : ""}${selectedTopic.partitions} 个分区`
                              : "可多选"}
                        </span>
                      </div>
                      <Select
                        mode="multiple"
                        showSearch
                        allowClear
                        value={prodTopics}
                        onChange={switchTopic}
                        placeholder={
                          topics.length
                            ? "选择要发送的主题"
                            : "当前集群还没有主题，先创建"
                        }
                        style={{ width: "100%" }}
                        options={shownTopics.map((t) => ({
                          value: t.name,
                          label: t.name,
                        }))}
                        maxTagCount="responsive"
                        notFoundContent="没有匹配的主题"
                      />
                    </div>
                    <div>
                      <div className="mb-1 text-xs text-content-muted">
                        Key（可选）
                      </div>
                      <Input
                        value={prodKey}
                        onChange={(e) => setProdKey(e.target.value)}
                        placeholder="可选；批量投递支持 {{seq}} {{ts}} 等占位符"
                        className="font-mono"
                      />
                    </div>
                  </div>

                  <div
                    onKeyDown={(e) => {
                      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                        e.preventDefault();
                        if (advOpen) {
                          if (simJob?.status === "running") return;
                          runSim();
                        } else {
                          produce();
                        }
                      }
                    }}
                  >
                    <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                      Value（消息内容）
                      <span className="text-danger">*</span>
                      <span className="ml-auto text-[10px] text-content-faint">
                        {prodValue.length} 字符 · Ctrl+Enter{" "}
                        {advOpen ? "投递" : "发送"}
                      </span>
                    </div>
                    <Input.TextArea
                      value={prodValue}
                      onChange={(e) => setProdValue(e.target.value)}
                      onKeyDown={(e) => {
                        if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                          e.preventDefault();
                          if (advOpen) {
                            if (simJob?.status === "running") return;
                            runSim();
                          } else {
                            produce();
                          }
                        }
                      }}
                      placeholder={'{"event":"test","ts":1700000000}'}
                      autoSize={{ minRows: 8, maxRows: 18 }}
                      className="font-mono"
                    />
                    {advOpen && (
                      <div className="mt-1 text-[10px] text-content-faint">
                        批量投递时这条 Value 作为模板，可用{" "}
                        {"{{seq}} {{uuid}} {{ts}} {{topic}}"}{" "}
                        占位符；留空则由后端生成内置 JSON
                      </div>
                    )}
                  </div>

                  {/* 高级：分隔线上的胶囊折叠把手，展开后配置直接长在下方 */}
                  <div className="relative flex items-center justify-center py-1">
                    <div className="absolute inset-x-0 top-1/2 h-px bg-line-subtle" />
                    <button
                      type="button"
                      title={advOpen ? "高级配置" : "高级配置"}
                      onClick={() => setAdvOpen((o) => !o)}
                      className={`relative z-10 flex cursor-pointer items-center gap-1 rounded-full border bg-surface-panel px-2.5 py-[3px] text-[11px] shadow-sm transition-colors ${
                        advOpen
                          ? "border-primary/40 text-primary"
                          : "border-line text-content-muted hover:border-primary/40 hover:text-primary"
                      }`}
                    >
                      {"高级设置"}
                      <ChevronDown
                        className={`h-3 w-3 transition-transform ${advOpen ? "rotate-180" : ""}`}
                      />
                    </button>
                  </div>

                  {advOpen && (
                    <div className="space-y-2.5 rounded border border-line-subtle bg-surface-raised p-2">
                      <div>
                        <div className="mb-1 text-xs text-content-muted">
                          观察消费者组（可选，用来对比发送前后的 lag）
                        </div>
                        <Select
                          mode="multiple"
                          value={simForm.groups}
                          onChange={(v) =>
                            setSimForm({ ...simForm, groups: v })
                          }
                          style={{ width: "100%" }}
                          placeholder={
                            groups.length
                              ? "选择消费者组"
                              : "当前集群没有消费者组"
                          }
                          options={groups.map((g) => ({
                            value: g,
                            label: g,
                          }))}
                          maxTagCount="responsive"
                        />
                      </div>
                      <div className="grid grid-cols-3 gap-2">
                        <div>
                          <div className="mb-1 text-xs text-content-muted">
                            每主题条数
                          </div>
                          <InputNumber
                            min={1}
                            max={5000}
                            value={simForm.count}
                            onChange={(v) =>
                              setSimForm({ ...simForm, count: v ?? 1 })
                            }
                            style={{ width: "100%" }}
                          />
                        </div>
                        <div>
                          <div className="mb-1 text-xs text-content-muted">
                            速率（条/秒）
                          </div>
                          <InputNumber
                            min={0}
                            max={5000}
                            value={simForm.rate}
                            onChange={(v) =>
                              setSimForm({ ...simForm, rate: v ?? 1 })
                            }
                            placeholder="0 不限速"
                            style={{ width: "100%" }}
                          />
                        </div>
                        <div>
                          <div className="mb-1 text-xs text-content-muted">
                            分区（-1 自动）
                          </div>
                          <InputNumber
                            min={-1}
                            max={9999}
                            value={simForm.partition}
                            onChange={(v) =>
                              setSimForm({ ...simForm, partition: v ?? -1 })
                            }
                            style={{ width: "100%" }}
                          />
                        </div>
                      </div>
                      <div>
                        <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                          Headers
                          <span className="text-[10px] text-content-faint">
                            值支持同样占位符
                          </span>
                          <button
                            type="button"
                            onClick={() =>
                              setSimForm({
                                ...simForm,
                                headers: [
                                  ...simForm.headers,
                                  { key: "", value: "" },
                                ],
                              })
                            }
                            className="ml-auto cursor-pointer rounded border border-line px-1.5 py-0.5 text-[11px] text-content-muted hover:text-primary"
                          >
                            新增一行
                          </button>
                        </div>
                        {simForm.headers.length === 0 ? (
                          <div className="rounded border border-dashed border-line px-2 py-2 text-[11px] text-content-faint">
                            没有 header，点「新增一行」添加
                          </div>
                        ) : (
                          <div className="space-y-1.5">
                            {simForm.headers.map((h, i) => (
                              <div
                                key={i}
                                className="flex items-center gap-1.5"
                              >
                                <Input
                                  value={h.key}
                                  placeholder="key"
                                  className="font-mono"
                                  onChange={(e) => {
                                    const next = [...simForm.headers];
                                    next[i] = {
                                      ...next[i],
                                      key: e.target.value,
                                    };
                                    setSimForm({ ...simForm, headers: next });
                                  }}
                                />
                                <Input
                                  value={h.value}
                                  placeholder="value"
                                  className="font-mono"
                                  onChange={(e) => {
                                    const next = [...simForm.headers];
                                    next[i] = {
                                      ...next[i],
                                      value: e.target.value,
                                    };
                                    setSimForm({ ...simForm, headers: next });
                                  }}
                                />
                                <button
                                  type="button"
                                  title="删除该行"
                                  onClick={() =>
                                    setSimForm({
                                      ...simForm,
                                      headers: simForm.headers.filter(
                                        (_, j) => j !== i,
                                      ),
                                    })
                                  }
                                  className="shrink-0 cursor-pointer rounded border border-line px-1.5 py-1 text-[11px] text-content-muted hover:border-danger/40 hover:text-danger"
                                >
                                  删除
                                </button>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>

                      {/* 循环发送：定时器在前端，关页面即停；开关只决定下方主按钮走不走循环 */}
                      <div className="rounded border border-line-subtle">
                        <div className="flex items-center gap-1.5 px-2 pb-0.5 pt-1.5 text-[11px] text-content-muted">
                          <label className="flex cursor-pointer items-center gap-1.5">
                            <input
                              type="checkbox"
                              checked={loopMode}
                              disabled={simLoopStat.running}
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
                            <div className="mb-1 text-[10px] text-content-faint">
                              间隔（秒）
                            </div>
                            <InputNumber
                              min={1}
                              max={3600}
                              value={simLoop.intervalSec}
                              disabled={simLoopStat.running}
                              onChange={(v) =>
                                setSimLoop({ ...simLoop, intervalSec: v ?? 5 })
                              }
                              style={{ width: "100%" }}
                            />
                          </div>
                          <div>
                            <div className="mb-1 text-[10px] text-content-faint">
                              总量上限（条）
                            </div>
                            <InputNumber
                              min={1}
                              max={2000000}
                              value={simLoop.totalLimit}
                              disabled={simLoopStat.running}
                              onChange={(v) =>
                                setSimLoop({
                                  ...simLoop,
                                  totalLimit: v ?? 1000,
                                })
                              }
                              style={{ width: "100%" }}
                            />
                          </div>
                          <div>
                            <div className="mb-1 text-[10px] text-content-faint">
                              最大轮次（0 不限）
                            </div>
                            <InputNumber
                              min={0}
                              max={100000}
                              value={simLoop.maxRounds}
                              disabled={simLoopStat.running}
                              onChange={(v) =>
                                setSimLoop({ ...simLoop, maxRounds: v ?? 0 })
                              }
                              style={{ width: "100%" }}
                            />
                          </div>
                          <div>
                            <div className="mb-1 text-[10px] text-content-faint">
                              连续失败即止
                            </div>
                            <InputNumber
                              min={1}
                              max={100}
                              value={simLoop.failLimit}
                              disabled={simLoopStat.running}
                              onChange={(v) =>
                                setSimLoop({ ...simLoop, failLimit: v ?? 5 })
                              }
                              style={{ width: "100%" }}
                            />
                          </div>
                        </div>
                        <div className="flex flex-wrap items-center gap-2 px-2 pb-2 pt-1.5">
                          {simLoopStat.rounds > 0 ||
                          simLoopStat.running ||
                          simLoopStat.reason ? (
                            <span className="text-[10px] text-content-muted">
                              第 {simLoopStat.rounds} 轮 ｜ 已发{" "}
                              {simLoopStat.sent} 条
                              {simLoopStat.failed > 0 && (
                                <span className="text-danger">
                                  （失败 {simLoopStat.failed}）
                                </span>
                              )}
                              {simLoopStat.reason && (
                                <span className="text-content-faint">
                                  {" "}
                                  ｜ {simLoopStat.reason}
                                </span>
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
                    {advOpen ? (
                      <>
                        {simLoopStat.running ? (
                          <Button
                            variant="outlined"
                            danger
                            onClick={stopSimLoop}
                          >
                            停止循环
                          </Button>
                        ) : simJob?.status === "running" && connId ? (
                          <Button
                            variant="outlined"
                            danger
                            onClick={() =>
                              cancelSim(connId, simJob.id).catch((e) =>
                                toastError("取消失败", e),
                              )
                            }
                          >
                            取消
                          </Button>
                        ) : (
                          <Button
                            type="primary"
                            icon={
                              loopMode ? (
                                <RotateCcw className="h-4 w-4" />
                              ) : (
                                <Send className="h-4 w-4" />
                              )
                            }
                            loading={simStarting}
                            disabled={prodTopics.length === 0}
                            onClick={loopMode ? runSimLoop : runSim}
                          >
                            {loopMode ? "开始循环投递" : "批量投递"}
                          </Button>
                        )}
                        <Button
                          variant="outlined"
                          disabled={!prodKey && !prodValue}
                          onClick={() => {
                            setProdKey("");
                            setProdValue("");
                          }}
                        >
                          清空
                        </Button>
                        <span className="ml-auto text-[11px] text-content-faint">
                          {prodTopics.length === 0
                            ? "先选至少一个目标主题"
                            : loopMode
                              ? `每轮 ${prodTopics.length} 个主题各投 ${simForm.count} 条，间隔 ${simLoop.intervalSec}s，上限 ${simLoop.totalLimit} 条${simLoop.maxRounds > 0 ? ` / ${simLoop.maxRounds} 轮` : ""}`
                              : `将向 ${prodTopics.length} 个主题各投 ${simForm.count} 条，共 ${
                                  prodTopics.length * simForm.count
                                } 条（单次上限 20 个主题 / 每主题 5000 条）`}
                        </span>
                      </>
                    ) : (
                      <>
                        <Button
                          type="primary"
                          icon={<Send className="h-4 w-4" />}
                          onClick={produce}
                          disabled={
                            prodTopics.length === 0 || !prodValue.trim()
                          }
                        >
                          发送
                        </Button>
                        <Button
                          variant="outlined"
                          disabled={!prodKey && !prodValue}
                          onClick={() => {
                            setProdKey("");
                            setProdValue("");
                          }}
                        >
                          清空
                        </Button>
                        <span className="ml-auto text-[11px] text-content-faint">
                          {prodTopics.length === 0
                            ? "先选一个目标主题"
                            : !prodValue.trim()
                              ? `将发送到 ${prodTopics.length > 1 ? `${prodTopics.length} 个主题` : prodTopics[0]}，先写点内容`
                              : `将发送到 ${prodTopics.length > 1 ? `${prodTopics.length} 个主题` : prodTopics[0]}`}
                        </span>
                      </>
                    )}
                  </div>

                  {(simJob ||
                    simLoopStat.running ||
                    simLoopStat.rounds > 0) && (
                    <div className="space-y-2 rounded border border-line-subtle bg-surface-raised p-2">
                      <div className="text-xs text-content-muted">投递进度</div>
                      {!simJob ? (
                        <div className="text-[11px] text-content-faint">
                          还没有任务。
                        </div>
                      ) : (
                        <>
                          <div className="flex items-center gap-2 text-[11px]">
                            <span
                              className={
                                simJob.status === "done"
                                  ? "text-success"
                                  : simJob.status === "error"
                                    ? "text-danger"
                                    : simJob.status === "cancelled"
                                      ? "text-warning"
                                      : "text-primary"
                              }
                            >
                              {simJob.status === "done"
                                ? "已完成"
                                : simJob.status === "error"
                                  ? "失败"
                                  : simJob.status === "cancelled"
                                    ? "已取消"
                                    : "发送中"}
                            </span>
                            <span className="text-content-muted">
                              {simJob.sent + simJob.failed}/{simJob.total}
                            </span>
                            {simJob.failed > 0 && (
                              <span className="text-danger">
                                失败 {simJob.failed}
                              </span>
                            )}
                            {!advOpen &&
                              simJob.status === "running" &&
                              connId && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    cancelSim(connId, simJob.id).catch((e) =>
                                      toastError("取消失败", e),
                                    )
                                  }
                                  className="cursor-pointer rounded border border-line px-1.5 py-0.5 text-[11px] text-content-muted hover:border-danger/40 hover:text-danger"
                                >
                                  取消
                                </button>
                              )}
                            <span className="ml-auto font-mono text-content-faint">
                              {simJob.id}
                            </span>
                          </div>
                          <div className="h-1.5 w-full overflow-hidden rounded bg-surface-sunken">
                            <div
                              className="h-full bg-primary transition-all"
                              style={{
                                width: `${Math.min(
                                  100,
                                  Math.round(
                                    ((simJob.sent + simJob.failed) /
                                      Math.max(1, simJob.total)) *
                                      100,
                                  ),
                                )}%`,
                              }}
                            />
                          </div>
                          {simJob.err && (
                            <div className="text-[11px] text-danger">
                              {simJob.err}
                            </div>
                          )}
                          <div className="max-h-56 overflow-auto rounded border border-line-subtle">
                            <table className="w-full text-[11px]">
                              <thead className="sticky top-0 bg-surface-raised text-content-muted">
                                <tr>
                                  <th className="px-2 py-1 text-left">主题</th>
                                  <th className="px-2 py-1 text-right">成功</th>
                                  <th className="px-2 py-1 text-right">失败</th>
                                </tr>
                              </thead>
                              <tbody>
                                {simJob.byTopic.map((r) => (
                                  <tr
                                    key={r.topic}
                                    className="border-t border-line-subtle"
                                  >
                                    <td
                                      className="px-2 py-1 font-mono"
                                      title={r.err || ""}
                                    >
                                      {r.topic}
                                    </td>
                                    <td className="px-2 py-1 text-right">
                                      {r.sent}
                                    </td>
                                    <td
                                      className={`px-2 py-1 text-right ${r.failed ? "text-danger" : ""}`}
                                    >
                                      {r.failed}
                                    </td>
                                  </tr>
                                ))}
                              </tbody>
                            </table>
                          </div>
                          {(simJob.baseline.length > 0 ||
                            simJob.final.length > 0) && (
                            <div className="space-y-1">
                              <div className="text-[11px] text-content-muted">
                                消费组 lag（发送前 → 发送后）
                              </div>
                              <div className="max-h-40 overflow-auto rounded border border-line-subtle">
                                <table className="w-full text-[11px]">
                                  <tbody>
                                    {simJob.final.map((f) => {
                                      const b = simJob.baseline.find(
                                        (x) =>
                                          x.group === f.group &&
                                          x.topic === f.topic,
                                      );
                                      const before = b?.lag ?? 0;
                                      return (
                                        <tr
                                          key={`${f.group}-${f.topic}`}
                                          className="border-t border-line-subtle"
                                        >
                                          <td className="px-2 py-1 font-mono">
                                            {f.group}
                                          </td>
                                          <td className="px-2 py-1 font-mono text-content-muted">
                                            {f.topic}
                                          </td>
                                          <td className="px-2 py-1 text-right font-mono">
                                            {before} →{" "}
                                            <span className="text-primary">
                                              {f.lag}
                                            </span>
                                          </td>
                                        </tr>
                                      );
                                    })}
                                  </tbody>
                                </table>
                              </div>
                            </div>
                          )}
                        </>
                      )}
                    </div>
                  )}
                </div>
              </div>
            )}

            {selected && !toolsOpen && tab === "configs" && (
              <div className="space-y-2">
                <div className="flex items-center gap-2 text-xs text-content-muted">
                  <Settings2 className="h-3.5 w-3.5" /> 主题配置（
                  {shownConfigs.length}）
                  <label className="ml-auto flex cursor-pointer items-center gap-1 text-[11px]">
                    <input
                      type="checkbox"
                      checked={showAllConfigs}
                      onChange={(e) => setShowAllConfigs(e.target.checked)}
                    />
                    显示默认值
                  </label>
                </div>
                <Table
                  size="small"
                  rowKey="key"
                  dataSource={shownConfigs}
                  pagination={{ pageSize: 50, hideOnSinglePage: true }}
                  scroll={{ x: "max-content" }}
                  columns={[
                    {
                      title: "配置项",
                      dataIndex: "key",
                      width: 260,
                      render: (v: string) => (
                        <span className="font-mono text-[12px]">{v}</span>
                      ),
                    },
                    {
                      title: "当前值",
                      dataIndex: "value",
                      render: (v: string, r: TopicConfig) =>
                        r.sensitive ? (
                          <span className="text-content-faint">
                            （敏感，不显示）
                          </span>
                        ) : (
                          <span className="font-mono text-[12px] break-all">
                            {v || "—"}
                          </span>
                        ),
                    },
                    { title: "来源", dataIndex: "source", width: 130 },
                    {
                      title: "操作",
                      width: 120,
                      render: (_: unknown, r: TopicConfig) => (
                        <div className="flex gap-2">
                          <button
                            type="button"
                            className="cursor-pointer text-[11px] text-primary hover:underline"
                            onClick={() =>
                              setCfgEdit({ key: r.key, value: r.value })
                            }
                          >
                            修改
                          </button>
                          {r.source !== "默认值" && (
                            <Popconfirm
                              title={`恢复 ${r.key} 为默认值`}
                              okText="恢复"
                              cancelText="取消"
                              onConfirm={() => {
                                alterTopicConfigs(connId, selected, [
                                  { name: r.key, value: null },
                                ])
                                  .then(() => {
                                    message.success("已恢复默认值");
                                    loadConfigs(selected);
                                  })
                                  .catch((e) => toastError("恢复失败", e));
                              }}
                            >
                              <button
                                type="button"
                                className="cursor-pointer text-[11px] text-content-muted hover:underline"
                              >
                                恢复默认
                              </button>
                            </Popconfirm>
                          )}
                        </div>
                      ),
                    },
                  ]}
                />
                <div className="text-[11px] text-content-muted">
                  默认隐藏「默认值」来源的配置项；改动会以 topic
                  动态配置写入（只影响这个主题）。
                </div>
              </div>
            )}

            {!toolsOpen && showCluster && (
              <div className="space-y-3">
                <div className="flex items-center gap-1.5 text-xs text-content-muted">
                  <Server className="h-3.5 w-3.5" /> 集群概览
                  <Button
                    size="small"
                    variant="outlined"
                    className="ml-auto"
                    onClick={load}
                  >
                    重新读取
                  </Button>
                </div>
                {!cluster ? (
                  <div className="rounded-lg border border-line-subtle bg-surface-panel p-3 text-xs text-content-faint">
                    尚未取到集群信息
                  </div>
                ) : (
                  <>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-4">
                      <InfoCell
                        label="Cluster ID"
                        value={cluster.clusterId || "—"}
                        mono
                      />
                      <InfoCell
                        label="Controller"
                        value={String(cluster.controller)}
                      />
                      <InfoCell
                        label="Broker 数"
                        value={String(cluster.brokers.length)}
                      />
                      <InfoCell
                        label="主题数"
                        value={String(cluster.topicCount)}
                      />
                    </div>
                    <div className="rounded-lg border border-line-subtle bg-surface-panel p-3">
                      <div className="mb-1 text-xs text-content-muted">
                        配置的引导节点（bootstrap）
                      </div>
                      <div className="font-mono text-xs text-content-secondary">
                        {cluster.bootstrap.join(", ")}
                      </div>
                    </div>
                    <Table
                      size="small"
                      rowKey="nodeId"
                      dataSource={cluster.brokers}
                      pagination={false}
                      columns={[
                        { title: "Node", dataIndex: "nodeId", width: 70 },
                        { title: "Host", dataIndex: "host" },
                        {
                          title: "Port",
                          dataIndex: "port",
                          width: 80,
                          align: "right",
                        },
                        {
                          title: "Rack",
                          dataIndex: "rack",
                          render: (v: string) => v || "—",
                        },
                        {
                          title: "",
                          dataIndex: "controller",
                          width: 90,
                          render: (v: boolean) =>
                            v ? (
                              <span className="rounded bg-primary/15 px-1.5 py-0.5 text-[11px] text-primary">
                                controller
                              </span>
                            ) : null,
                        },
                      ]}
                    />
                    <div className="rounded-lg border border-line-subtle bg-surface-panel p-3 text-[11px] leading-5 text-content-muted">
                      ZooKeeper：{cluster.zookeeper || "未配置"}。Kafka
                      客户端连接只需要 bootstrap broker，不需要 ZooKeeper；ZK
                      模式集群（Kafka 2.x）的元数据由 ZooKeeper 维护，
                      如需直接查看节点树，请在连接管理里另建一个 ZooKeeper
                      连接。
                    </div>

                    {/* 分区健康：URP / 离线 / ISR 收缩 */}
                    <div className="flex items-center gap-1.5 text-xs text-content-muted">
                      <AlertCircle className="h-3.5 w-3.5" /> 分区健康
                      {opsLoading && (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      )}
                    </div>
                    <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                      <InfoCell
                        label="分区总数"
                        value={health ? String(health.totalPartitions) : "—"}
                      />
                      <InfoCell
                        label="副本不足 (URP)"
                        value={
                          health ? String(health.underReplicated.length) : "—"
                        }
                        tone={
                          health && health.underReplicated.length > 0
                            ? "warn"
                            : undefined
                        }
                      />
                      <InfoCell
                        label="离线分区"
                        value={health ? String(health.offline.length) : "—"}
                        tone={
                          health && health.offline.length > 0
                            ? "danger"
                            : undefined
                        }
                      />
                      <InfoCell
                        label="ISR 收缩"
                        value={health ? String(health.isrShrunk.length) : "—"}
                        tone={
                          health && health.isrShrunk.length > 0
                            ? "warn"
                            : undefined
                        }
                      />
                    </div>
                    {health && health.isrShrunk.length > 0 ? (
                      <Table
                        size="small"
                        rowKey={(r: PartitionHealth) =>
                          `${r.topic}-${r.partition}`
                        }
                        dataSource={health.isrShrunk}
                        pagination={{ pageSize: 8, size: "small" }}
                        columns={[
                          { title: "主题", dataIndex: "topic" },
                          { title: "分区", dataIndex: "partition", width: 60 },
                          { title: "Leader", dataIndex: "leader", width: 70 },
                          {
                            title: "副本",
                            dataIndex: "replicas",
                            render: (v: number[]) => v.join(","),
                          },
                          {
                            title: "ISR",
                            dataIndex: "isr",
                            render: (v: number[], r: PartitionHealth) => (
                              <span
                                className={
                                  v.length < r.replicas.length
                                    ? "text-warning"
                                    : ""
                                }
                              >
                                {v.join(",")}
                              </span>
                            ),
                          },
                          {
                            title: "状态",
                            dataIndex: "offline",
                            width: 90,
                            render: (v: boolean) =>
                              v ? (
                                <span className="text-danger">离线</span>
                              ) : (
                                <span className="text-warning">副本不足</span>
                              ),
                          },
                        ]}
                      />
                    ) : (
                      health && (
                        <div className="rounded-lg border border-line-subtle bg-surface-panel p-2.5 text-[11px] text-success">
                          所有分区 ISR 完整，没有副本不足或离线分区。
                        </div>
                      )
                    )}

                    {/* Broker 配置 */}
                    <div className="mt-2 flex items-center gap-1.5 text-xs text-content-muted">
                      <Settings2 className="h-3.5 w-3.5" /> Broker 配置
                      <span className="text-content-faint">
                        共 {brokerCfg.length} 项
                      </span>
                      <div className="ml-auto flex items-center gap-1.5">
                        <Select
                          size="small"
                          className="w-[110px]"
                          value={brokerSel}
                          onChange={(v) => setBrokerSel(v)}
                          options={[
                            { value: "all", label: "全部 broker" },
                            ...(cluster?.brokers ?? []).map((b) => ({
                              value: b.nodeId,
                              label: `broker ${b.nodeId}`,
                            })),
                          ]}
                        />
                        <Input
                          size="small"
                          className="w-[160px]"
                          allowClear
                          placeholder="按配置名过滤"
                          value={brokerQ}
                          onChange={(e) => setBrokerQ(e.target.value)}
                        />
                      </div>
                    </div>
                    <Table
                      size="small"
                      rowKey={(r: BrokerConfig) => `${r.broker}-${r.key}`}
                      dataSource={brokerCfg.filter(
                        (c) =>
                          (brokerSel === "all" || c.broker === brokerSel) &&
                          (!brokerQ.trim() ||
                            c.key
                              .toLowerCase()
                              .includes(brokerQ.trim().toLowerCase())),
                      )}
                      pagination={{ pageSize: 8, size: "small" }}
                      columns={[
                        { title: "Broker", dataIndex: "broker", width: 70 },
                        {
                          title: "配置项",
                          dataIndex: "key",
                          width: 220,
                          ellipsis: true,
                        },
                        {
                          title: "值",
                          dataIndex: "value",
                          ellipsis: true,
                          render: (v: string) =>
                            v || (
                              <span className="text-content-faint">未设置</span>
                            ),
                        },
                        { title: "来源", dataIndex: "source", width: 120 },
                        {
                          title: "",
                          width: 80,
                          render: (_: unknown, r: BrokerConfig) => (
                            <Button
                              size="small"
                              variant="text"
                              disabled={r.readOnly || r.sensitive}
                              title={
                                r.readOnly
                                  ? "静态配置，需改配置文件并重启"
                                  : r.sensitive
                                    ? "敏感配置不可读改"
                                    : undefined
                              }
                              onClick={() => {
                                setBrokerEdit(r);
                                setBrokerNewValue("");
                              }}
                            >
                              修改
                            </Button>
                          ),
                        },
                      ]}
                    />

                    {/* ACL */}
                    <div className="mt-2 flex items-center gap-1.5 text-xs text-content-muted">
                      <Users className="h-3.5 w-3.5" /> ACL 授权
                      <span className="text-content-faint">
                        共 {acls.length} 条
                      </span>
                      <Button
                        size="small"
                        variant="outlined"
                        className="ml-auto"
                        icon={<Plus className="h-3 w-3" />}
                        onClick={() => setAclOpen(true)}
                      >
                        新增 ACL
                      </Button>
                    </div>
                    {acls.length === 0 ? (
                      <div className="rounded-lg border border-line-subtle bg-surface-panel p-2.5 text-[11px] text-content-faint">
                        没有 ACL 或 broker 未开启
                        authorizer（`authorizer.class.name`）。
                      </div>
                    ) : (
                      <Table
                        size="small"
                        rowKey={(r: ACLRule, i) =>
                          `${r.principal}-${r.host}-${r.resourceType}-${r.resourceName}-${r.operation}-${r.permission}-${i}`
                        }
                        dataSource={acls}
                        pagination={{ pageSize: 8, size: "small" }}
                        columns={[
                          { title: "Principal", dataIndex: "principal" },
                          { title: "Host", dataIndex: "host", width: 110 },
                          {
                            title: "资源类型",
                            dataIndex: "resourceType",
                            width: 100,
                          },
                          {
                            title: "资源名",
                            dataIndex: "resourceName",
                            ellipsis: true,
                          },
                          { title: "操作", dataIndex: "operation", width: 90 },
                          {
                            title: "权限",
                            dataIndex: "permission",
                            width: 80,
                            render: (v: string) =>
                              v.toLowerCase().includes("deny") ? (
                                <span className="text-danger">{v}</span>
                              ) : (
                                <span className="text-success">{v}</span>
                              ),
                          },
                          { title: "匹配", dataIndex: "pattern", width: 90 },
                          {
                            title: "",
                            width: 60,
                            render: (_: unknown, r: ACLRule) => (
                              <Popconfirm
                                title="删除这条 ACL？"
                                onConfirm={() => removeACL(r)}
                              >
                                <Button
                                  size="small"
                                  variant="text"
                                  icon={<Trash2 className="h-3 w-3" />}
                                />
                              </Popconfirm>
                            ),
                          },
                        ]}
                      />
                    )}

                    {/* 日志目录 */}
                    <div className="mt-2 flex items-center gap-1.5 text-xs text-content-muted">
                      <Server className="h-3.5 w-3.5" /> 日志目录
                      <span className="text-content-faint">
                        共 {logDirs.length} 个
                      </span>
                    </div>
                    {logDirs.length === 0 ? (
                      <div className="rounded-lg border border-line-subtle bg-surface-panel p-2.5 text-[11px] text-content-faint">
                        没有取到日志目录信息（broker 版本过低或未授权
                        DescribeLogDirs）。
                      </div>
                    ) : (
                      <Table
                        size="small"
                        rowKey={(r: LogDir) => `${r.broker}-${r.path}`}
                        dataSource={logDirs}
                        pagination={false}
                        columns={[
                          { title: "Broker", dataIndex: "broker", width: 70 },
                          { title: "路径", dataIndex: "path" },
                          {
                            title: "分区数据 / 磁盘总量",
                            width: 190,
                            render: (_: unknown, r: LogDir) =>
                              r.total > 0
                                ? `${fmtBytes(r.used)} / ${fmtBytes(r.total)}`
                                : fmtBytes(r.used),
                          },
                          {
                            title: "磁盘剩余",
                            dataIndex: "free",
                            width: 120,
                            align: "right",
                            render: (v: number) => (v >= 0 ? fmtBytes(v) : "—"),
                          },
                        ]}
                      />
                    )}
                  </>
                )}
              </div>
            )}

            {!toolsOpen && tab === "schema" && (
              <div className="space-y-3">
                <div className="flex items-center gap-1.5 text-xs text-content-muted">
                  <ListTree className="h-3.5 w-3.5" /> Schema Registry
                  <span className="text-content-faint">
                    共 {subjects.length} 个 subject
                  </span>
                  <Button
                    size="small"
                    variant="outlined"
                    className="ml-auto"
                    icon={<RefreshCw className="h-3 w-3" />}
                    loading={srLoading}
                    onClick={loadSchema}
                  >
                    刷新
                  </Button>
                </div>
                {srError ? (
                  <div className="rounded-lg border border-warning/35 bg-warning/5 p-3 text-[11px] leading-5 text-content-muted">
                    该连接还没有可用的 Schema Registry：在「连接 → 编辑 → Schema
                    Registry」里填地址（如 http://127.0.0.1:8081）后重试。
                    <div className="mt-1 font-mono text-[11px] text-warning">
                      {srError}
                    </div>
                  </div>
                ) : (
                  <div className="grid grid-cols-1 gap-3 lg:grid-cols-[280px_1fr]">
                    <div className="rounded-lg border border-line-subtle bg-surface-panel">
                      {subjects.length === 0 ? (
                        <div className="p-3 text-[11px] text-content-faint">
                          {srLoading ? "读取中…" : "没有 subject"}
                        </div>
                      ) : (
                        subjects.map((s) => (
                          <div
                            key={s.subject}
                            className={`cursor-pointer border-b border-line-subtle px-2.5 py-1.5 text-xs last:border-0 hover:bg-surface-raised ${
                              srPick === s.subject
                                ? "bg-primary/10 text-primary"
                                : "text-content-secondary"
                            }`}
                            onClick={() => openSchema(s.subject, "latest")}
                          >
                            <div className="truncate" title={s.subject}>
                              {s.subject}
                            </div>
                            <div className="text-[10px] text-content-faint">
                              版本{" "}
                              {s.versions.length ? s.versions.join(", ") : "—"}
                            </div>
                          </div>
                        ))
                      )}
                    </div>
                    <div className="min-w-0 rounded-lg border border-line-subtle bg-surface-panel p-3">
                      {!srSchema ? (
                        <div className="text-[11px] text-content-faint">
                          从左侧选一个 subject 查看 schema。
                        </div>
                      ) : (
                        <>
                          <div className="mb-2 flex flex-wrap items-center gap-2 text-[11px] text-content-muted">
                            <span className="font-mono text-content">
                              {srSchema.subject}
                            </span>
                            <span>版本 {srSchema.version}</span>
                            <span>id {srSchema.id}</span>
                            <span>{srSchema.schemaType}</span>
                            {srVersion && (
                              <Button
                                size="small"
                                variant="text"
                                onClick={() =>
                                  openSchema(srSchema.subject, "latest")
                                }
                              >
                                回到最新
                              </Button>
                            )}
                          </div>
                          <textarea
                            readOnly
                            value={pretty(srSchema.schema)}
                            className="h-[420px] w-full resize-none rounded border border-line-subtle bg-surface-sunken p-2 font-mono text-[11px] leading-4 text-content"
                          />
                        </>
                      )}
                    </div>
                  </div>
                )}
              </div>
            )}

            {!toolsOpen && showClients && (
              <div className="space-y-3">
                <div className="flex items-center gap-1.5 text-xs text-content-muted">
                  <MonitorSmartphone className="h-3.5 w-3.5" />{" "}
                  客户端（消费者组成员）
                  <span className="text-content-faint">
                    共 {members.length} 行 / {groups.length} 个组
                  </span>
                  <Button
                    size="small"
                    variant="outlined"
                    className="ml-auto"
                    onClick={load}
                  >
                    刷新
                  </Button>
                  <Button
                    size="small"
                    variant="outlined"
                    danger
                    onClick={() => {
                      cleanEmptyGroups(connId, true)
                        .then((res) => {
                          if (!res.groups || res.groups.length === 0) {
                            message.info("没有可清理的空组");
                            return;
                          }
                          setCleanList(res.groups);
                          setCleanOpen(true);
                        })
                        .catch((e) => toastError("扫描空组失败", e));
                    }}
                  >
                    清理空组
                  </Button>
                </div>
                <Table
                  size="small"
                  rowKey={(r) =>
                    `${r.group}|${r.memberId || r.clientId || "empty"}`
                  }
                  dataSource={members}
                  pagination={{ pageSize: 20, hideOnSinglePage: true }}
                  scroll={{ x: "max-content" }}
                  columns={[
                    { title: "消费者组", dataIndex: "group", width: 180 },
                    {
                      title: "状态",
                      dataIndex: "state",
                      width: 100,
                      render: (v: string) => (
                        <span
                          className={
                            v === "Stable"
                              ? "text-success"
                              : v === "Empty"
                                ? "text-content-faint"
                                : "text-warning"
                          }
                        >
                          {v || "—"}
                        </span>
                      ),
                    },
                    {
                      title: "策略",
                      dataIndex: "protocol",
                      width: 150,
                      render: (v: string, r) => v || r.protocolType || "—",
                    },
                    {
                      title: "成员数",
                      dataIndex: "memberCount",
                      width: 80,
                      align: "right",
                      sorter: (a, b) => a.memberCount - b.memberCount,
                    },
                    {
                      title: "Client ID",
                      dataIndex: "clientId",
                      render: (v: string) => v || "—",
                    },
                    {
                      title: "Client Host",
                      dataIndex: "clientHost",
                      render: (v: string) => v || "—",
                    },
                    {
                      title: "订阅主题",
                      dataIndex: "topics",
                      render: (v: string[]) =>
                        v && v.length ? v.join(", ") : "—",
                    },
                    {
                      title: "分配的分区",
                      dataIndex: "partitions",
                      render: (v: string[]) =>
                        v && v.length ? (
                          <span className="font-mono text-[11px]">
                            {v.join(", ")}
                          </span>
                        ) : (
                          "—"
                        ),
                    },
                    {
                      title: "Coordinator",
                      dataIndex: "coordinator",
                      width: 110,
                      align: "right",
                    },
                    {
                      title: "Member ID",
                      dataIndex: "memberId",
                      render: (v: string) => (
                        <span className="font-mono text-[11px] text-content-faint">
                          {v || "—"}
                        </span>
                      ),
                    },
                  ]}
                />
                <div className="text-[11px] leading-5 text-content-muted">
                  每一行是 DescribeGroups 返回的成员：Client ID / Host
                  是消费端自己报的标识与机器，「分配的分区」
                  是该成员当前拿到的分区；成员数为 0
                  的行表示组已无在线消费者、只保留提交位点，可用「清理空组」一次删掉。
                </div>
              </div>
            )}
          </div>
        </div>
      </div>

      {/* 新建主题 */}
      <Modal
        title="新建主题"
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={submitCreateTopic}
        okText="创建"
        cancelText="取消"
        destroyOnClose
      >
        <div className="space-y-3 py-2">
          <div>
            <div className="mb-1 text-xs text-content-muted">主题名</div>
            <Input
              value={newTopic}
              onChange={(e) => setNewTopic(e.target.value)}
              placeholder="例如：order-events"
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">分区数</div>
              <InputNumber
                min={1}
                max={512}
                value={newPartitions}
                onChange={(v) => setNewPartitions(v ?? 1)}
                style={{ width: "100%" }}
              />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">副本数</div>
              <InputNumber
                min={1}
                max={16}
                value={newReplication}
                onChange={(v) => setNewReplication(v ?? 1)}
                style={{ width: "100%" }}
              />
            </div>
          </div>
          <div className="text-[11px] leading-5 text-content-muted">
            副本数不能超过集群可用 broker 数；单机环境填 1。
          </div>
        </div>
      </Modal>

      {/* 增加分区 */}
      <Modal
        title={`增加分区 · ${selected}`}
        open={partOpen}
        onCancel={() => setPartOpen(false)}
        onOk={submitPartitions}
        okText="增加"
        cancelText="取消"
        destroyOnClose
      >
        <div className="space-y-3 py-2">
          <div className="text-xs text-content-muted">
            当前 {partitions.length} 个分区，只能增加不能减少。
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">目标分区总数</div>
            <InputNumber
              min={partitions.length + 1}
              max={1024}
              value={partTotal}
              onChange={(v) => setPartTotal(v ?? partitions.length + 1)}
              style={{ width: "100%" }}
            />
          </div>
        </div>
      </Modal>

      {/* 重置消费位点 */}
      <Modal
        title={`重置消费位点 · ${selectedGroup}`}
        open={resetOpen}
        onCancel={() => setResetOpen(false)}
        width={620}
        footer={[
          <Button key="cancel" onClick={() => setResetOpen(false)}>
            取消
          </Button>,
          <Button key="preview" onClick={() => runReset(true)}>
            预览
          </Button>,
          <Button
            key="ok"
            type="primary"
            danger
            onClick={() => runReset(false)}
          >
            执行重置
          </Button>,
        ]}
        destroyOnClose
      >
        <div className="space-y-3 py-2">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <div className="mb-1 text-xs text-content-muted">主题</div>
              <Select
                value={resetTopic}
                onChange={setResetTopic}
                style={{ width: "100%" }}
                options={[
                  { label: "该组所有已提交主题", value: "" },
                  ...topics.map((t) => ({ label: t.name, value: t.name })),
                ]}
              />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">重置方式</div>
              <Select
                value={resetStrategy}
                onChange={(v) => setResetStrategy(v as ResetStrategy)}
                style={{ width: "100%" }}
                options={[
                  { label: "最新（latest）", value: "latest" },
                  { label: "最早（earliest）", value: "earliest" },
                  { label: "指定 offset", value: "offset" },
                  { label: "按时间点", value: "timestamp" },
                ]}
              />
            </div>
          </div>
          {resetStrategy === "offset" && (
            <div>
              <div className="mb-1 text-xs text-content-muted">目标 offset</div>
              <InputNumber
                min={0}
                value={resetOffset}
                onChange={(v) => setResetOffset(v ?? 0)}
                style={{ width: "100%" }}
              />
            </div>
          )}
          {resetStrategy === "timestamp" && (
            <div>
              <div className="mb-1 text-xs text-content-muted">
                时间点（本地时间）
              </div>
              <input
                type="datetime-local"
                value={resetTs}
                onChange={(e) => setResetTs(e.target.value)}
                className="w-full rounded-md border border-line bg-surface px-2 py-1.5 text-sm text-content"
              />
              <div className="mt-1 text-[11px] text-content-faint">
                重置到该时间点之后的第一条消息
              </div>
            </div>
          )}
          <div className="text-[11px] leading-5 text-content-muted">
            组里还有活跃消费者时 broker
            会拒绝，先把消费端停掉；执行前建议先点「预览」核对 from → to。
          </div>
          {resetPreview && (
            <Table
              size="small"
              rowKey={(r) => `${r.topic}-${r.partition}`}
              dataSource={resetPreview}
              pagination={{ pageSize: 8, hideOnSinglePage: true }}
              columns={[
                { title: "主题", dataIndex: "topic" },
                { title: "分区", dataIndex: "partition", width: 70 },
                {
                  title: "当前 offset",
                  dataIndex: "from",
                  width: 120,
                  align: "right",
                },
                {
                  title: "目标 offset",
                  dataIndex: "to",
                  width: 120,
                  align: "right",
                },
              ]}
            />
          )}
        </div>
      </Modal>

      {/* 删除消息 */}
      <Modal
        title={`删除消息 · ${selected}`}
        open={trimOpen}
        onCancel={() => setTrimOpen(false)}
        width={620}
        footer={[
          <Button key="cancel" onClick={() => setTrimOpen(false)}>
            取消
          </Button>,
          <Button key="preview" onClick={() => runTrim(true)}>
            预览
          </Button>,
          <Button key="ok" type="primary" danger onClick={() => runTrim(false)}>
            执行删除
          </Button>,
        ]}
        destroyOnClose
      >
        <div className="space-y-3 py-2">
          <Radio.Group
            value={trimMode}
            onChange={(e) => setTrimMode(e.target.value)}
          >
            <Radio value="offset">截断到指定 offset</Radio>
            <Radio value="end">清空主题（删到末尾）</Radio>
          </Radio.Group>
          {trimMode === "offset" && (
            <div className="space-y-2">
              <div className="text-xs text-content-muted">
                填每个分区的目标 offset：该 offset
                之前的消息会被删除，它将成为分区新的最早 offset。
              </div>
              {partitions.length === 0 && (
                <div className="text-[11px] text-content-faint">
                  分区还没加载，先打开「分区」页签或刷新
                </div>
              )}
              {partitions.map((p) => (
                <div key={p.partition} className="flex items-center gap-2">
                  <span className="w-24 shrink-0 font-mono text-xs text-content-secondary">
                    分区 {p.partition}
                  </span>
                  <InputNumber
                    min={0}
                    max={p.endOffset}
                    value={trimOffsets[String(p.partition)] ?? 0}
                    onChange={(v) =>
                      setTrimOffsets((s) => ({
                        ...s,
                        [String(p.partition)]: v ?? 0,
                      }))
                    }
                    style={{ width: 160 }}
                  />
                  <span className="text-[11px] text-content-faint">
                    末尾 {p.endOffset}
                  </span>
                </div>
              ))}
            </div>
          )}
          <div className="rounded-md border border-danger/35 bg-danger/5 p-2 text-[11px] leading-5 text-danger">
            删除不可恢复，且只对当前主题生效。生产环境建议先「预览」，确认受影响的分区与
            low watermark。
          </div>
          {trimPreview && (
            <Table
              size="small"
              rowKey="partition"
              dataSource={trimPreview}
              pagination={{ pageSize: 8, hideOnSinglePage: true }}
              columns={[
                { title: "分区", dataIndex: "partition", width: 70 },
                {
                  title: "新的最早 offset",
                  dataIndex: "lowWatermark",
                  align: "right",
                },
              ]}
            />
          )}
        </div>
      </Modal>

      {/* 修改主题配置 */}
      <Modal
        title={`修改配置 · ${cfgEdit?.key ?? ""}`}
        open={!!cfgEdit}
        onCancel={() => setCfgEdit(null)}
        onOk={saveConfig}
        okText="保存"
        cancelText="取消"
        destroyOnClose
      >
        <div className="space-y-2 py-2">
          <div className="text-xs text-content-muted">留空表示恢复默认值。</div>
          <Input
            value={cfgEdit?.value ?? ""}
            onChange={(e) =>
              setCfgEdit((c) => (c ? { ...c, value: e.target.value } : c))
            }
            className="font-mono"
          />
        </div>
      </Modal>

      {/* 清理空组 */}
      <Modal
        title="清理空消费者组"
        open={cleanOpen}
        onCancel={() => setCleanOpen(false)}
        onOk={runClean}
        okText="全部删除"
        okButtonProps={{ danger: true }}
        cancelText="取消"
        destroyOnClose
      >
        <div className="space-y-2 py-2 text-xs">
          <div className="text-content-muted">
            以下 {cleanList.length}{" "}
            个组当前没有在线成员，删除会连同已提交的位点一起清掉（不可恢复）。
          </div>
          <div className="max-h-64 overflow-auto rounded border border-line-subtle bg-surface-panel p-2 font-mono text-[11px] text-content-secondary">
            {cleanList.map((g) => (
              <div key={g} className="truncate">
                {g}
              </div>
            ))}
          </div>
        </div>
      </Modal>

      {/* 导入位点 */}
      <Modal
        title={`导入位点 · ${selectedGroup}`}
        open={importOpen}
        onCancel={() => setImportOpen(false)}
        footer={[
          <Button
            key="cancel"
            size="small"
            variant="outlined"
            onClick={() => setImportOpen(false)}
          >
            取消
          </Button>,
          <Button
            key="preview"
            size="small"
            variant="outlined"
            onClick={() => runImport(true)}
          >
            校验预览
          </Button>,
          <Button
            key="ok"
            size="small"
            type="primary"
            onClick={() => runImport(false)}
          >
            提交
          </Button>,
        ]}
        destroyOnClose
        width={680}
      >
        <div className="space-y-2 py-2 text-xs">
          <div className="text-content-muted">
            每行 <span className="font-mono">topic,partition,offset</span>
            （也接受 tab 分隔或
            <span className="font-mono"> topic-partition,offset</span>）。offset
            必须落在该分区可读区间内，越界会被拒绝。
          </div>
          <Input.TextArea
            value={importText}
            onChange={(e) => setImportText(e.target.value)}
            autoSize={{ minRows: 8, maxRows: 16 }}
            className="font-mono"
            placeholder={"orders,0,1024\nevents,3,88"}
          />
          {importPreview && (
            <div className="rounded border border-line-subtle bg-surface-panel p-2">
              <div className="mb-1 text-content-muted">
                预览 {importPreview.length} 行
              </div>
              <div className="max-h-48 overflow-auto font-mono text-[11px]">
                {importPreview.map((r) => (
                  <div key={`${r.topic}-${r.partition}`}>
                    {r.topic}-{r.partition}: {r.from} → {r.to}
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      </Modal>

      {/* 副本重分配 */}
      <Modal
        title={`副本重分配 · ${selected}`}
        open={reassignOpen}
        onCancel={() => setReassignOpen(false)}
        onOk={() => {
          reassignPartitions(connId, {
            topic: selected,
            assignments: reassignPlan,
            dryRun: false,
          })
            .then((res) => {
              message.success(
                `已提交 ${res.assignments?.length ?? 0} 个分区的重分配`,
              );
              setReassignOpen(false);
              listPartitions(connId, selected)
                .then(setPartitions)
                .catch(() => undefined);
            })
            .catch((e) => toastError("重分配失败", e));
        }}
        okText="执行重分配"
        cancelText="取消"
        width={720}
        destroyOnClose
      >
        <div className="space-y-2 py-2 text-xs">
          <div className="text-content-muted">
            按存活 broker 轮询生成的新副本摆放，副本数沿用当前配置。执行后
            broker 会开始迁移数据，
            迁移期间磁盘与网络会有额外负载。请先核对再点执行。
          </div>
          <div className="max-h-80 overflow-auto rounded border border-line-subtle">
            <table className="w-full font-mono text-[11px]">
              <thead className="bg-surface-raised text-content-muted">
                <tr>
                  <th className="px-2 py-1 text-left">分区</th>
                  <th className="px-2 py-1 text-left">当前副本</th>
                  <th className="px-2 py-1 text-left">新副本</th>
                </tr>
              </thead>
              <tbody>
                {reassignPlan.map((a) => (
                  <tr key={a.partition} className="border-t border-line-subtle">
                    <td className="px-2 py-1">{a.partition}</td>
                    <td className="px-2 py-1 text-content-muted">
                      {(a.current ?? []).join(", ") || "—"}
                    </td>
                    <td className="px-2 py-1 text-primary">
                      {(a.replicas ?? []).join(", ")}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </Modal>

      {/* 单条转发 */}
      <Modal
        title="转发消息"
        open={!!fwd}
        onCancel={() => setFwd(null)}
        onOk={submitForward}
        okText="发送"
        cancelText="取消"
        destroyOnClose
        width={640}
      >
        <div className="space-y-3 py-2">
          <div className="text-xs text-content-muted">
            源：{fwd?.topic} / 分区 {fwd?.partition} / offset {fwd?.offset}
            （转发会重新生产一条新消息，头部不会带上）
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">目标主题</div>
            <AutoComplete
              value={fwdTopic}
              onChange={setFwdTopic}
              style={{ width: "100%" }}
              options={topics.map((t) => ({ value: t.name }))}
              placeholder="选择已有主题或直接输入新主题名"
              filterOption={(input, opt) =>
                String(opt?.value ?? "").includes(input)
              }
            />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">Key</div>
            <Input
              value={fwdKey}
              onChange={(e) => setFwdKey(e.target.value)}
              className="font-mono"
            />
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">Value</div>
            <Input.TextArea
              value={fwdValue}
              onChange={(e) => setFwdValue(e.target.value)}
              autoSize={{ minRows: 6, maxRows: 16 }}
              className="font-mono"
            />
          </div>
        </div>
      </Modal>
      {/* 修改 broker 配置 */}
      <Modal
        title={
          brokerEdit
            ? `修改 broker ${brokerEdit.broker} 的 ${brokerEdit.key}`
            : "修改 broker 配置"
        }
        open={!!brokerEdit}
        onCancel={() => setBrokerEdit(null)}
        onOk={() => saveBrokerCfg(false)}
        okText="保存"
        cancelText="取消"
        destroyOnClose
        width={560}
        footer={[
          <Button
            key="restore"
            variant="outlined"
            danger
            onClick={() => saveBrokerCfg(true)}
          >
            恢复默认
          </Button>,
          <Button
            key="cancel"
            variant="outlined"
            onClick={() => setBrokerEdit(null)}
          >
            取消
          </Button>,
          <Button key="ok" variant="solid" onClick={() => saveBrokerCfg(false)}>
            保存
          </Button>,
        ]}
      >
        <div className="space-y-3 py-2 text-xs">
          <div className="text-content-muted">
            当前值：
            <span className="font-mono text-content">
              {brokerEdit?.value || "未设置"}
            </span>
            （来源 {brokerEdit?.source}）
          </div>
          <div>
            <div className="mb-1 text-content-muted">新值</div>
            <Input
              value={brokerNewValue}
              onChange={(e) => setBrokerNewValue(e.target.value)}
              className="font-mono"
              placeholder={brokerEdit?.value || ""}
            />
          </div>
          <div className="text-[11px] leading-5 text-content-faint">
            写入的是 broker
            动态配置，通常立即生效；「恢复默认」等价于删除这项动态覆盖。
          </div>
        </div>
      </Modal>

      {/* 新增 ACL */}
      <Modal
        title="新增 ACL"
        open={aclOpen}
        onCancel={() => setAclOpen(false)}
        onOk={submitACL}
        okText="创建"
        cancelText="取消"
        destroyOnClose
        width={560}
      >
        <div className="space-y-3 py-2">
          <div className="text-[11px] text-content-muted">
            broker 需开启
            authorizer（`authorizer.class.name`）才会生效。Principal
            不带前缀时自动补 `User:`。
          </div>
          <div>
            <div className="mb-1 text-xs text-content-muted">Principal</div>
            <Input
              value={aclForm.principal}
              onChange={(e) =>
                setAclForm({ ...aclForm, principal: e.target.value })
              }
              placeholder="alice 或 User:alice"
              className="font-mono"
            />
          </div>
          <div className="grid grid-cols-2 gap-2">
            <div>
              <div className="mb-1 text-xs text-content-muted">Host</div>
              <Input
                value={aclForm.host}
                onChange={(e) =>
                  setAclForm({ ...aclForm, host: e.target.value })
                }
                className="font-mono"
              />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">资源类型</div>
              <Select
                value={aclForm.resourceType}
                onChange={(v) => setAclForm({ ...aclForm, resourceType: v })}
                options={[
                  { value: "topic", label: "topic" },
                  { value: "group", label: "group" },
                  { value: "cluster", label: "cluster" },
                ]}
                style={{ width: "100%" }}
              />
            </div>
          </div>
          {aclForm.resourceType !== "cluster" && (
            <div>
              <div className="mb-1 text-xs text-content-muted">
                {aclForm.resourceType === "topic" ? "主题名" : "消费者组名"}
              </div>
              {aclForm.resourceType === "topic" ? (
                <AutoComplete
                  value={aclForm.resourceName}
                  onChange={(v) => setAclForm({ ...aclForm, resourceName: v })}
                  options={topics.map((t) => ({ value: t.name }))}
                  style={{ width: "100%" }}
                  placeholder="主题名"
                  filterOption={(input, opt) =>
                    String(opt?.value ?? "").includes(input)
                  }
                />
              ) : (
                <AutoComplete
                  value={aclForm.resourceName}
                  onChange={(v) => setAclForm({ ...aclForm, resourceName: v })}
                  options={groups.map((g) => ({ value: g }))}
                  style={{ width: "100%" }}
                  placeholder="消费者组名"
                  filterOption={(input, opt) =>
                    String(opt?.value ?? "").includes(input)
                  }
                />
              )}
            </div>
          )}
          <div className="grid grid-cols-3 gap-2">
            <div>
              <div className="mb-1 text-xs text-content-muted">操作</div>
              <Select
                value={aclForm.operation}
                onChange={(v) => setAclForm({ ...aclForm, operation: v })}
                style={{ width: "100%" }}
                options={[
                  "read",
                  "write",
                  "create",
                  "delete",
                  "alter",
                  "describe",
                  "all",
                ].map((v) => ({
                  value: v,
                  label: v,
                }))}
              />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">权限</div>
              <Select
                value={aclForm.permission}
                onChange={(v) => setAclForm({ ...aclForm, permission: v })}
                style={{ width: "100%" }}
                options={[
                  { value: "allow", label: "allow" },
                  { value: "deny", label: "deny" },
                ]}
              />
            </div>
            <div>
              <div className="mb-1 text-xs text-content-muted">匹配</div>
              <Select
                value={aclForm.pattern}
                onChange={(v) => setAclForm({ ...aclForm, pattern: v })}
                style={{ width: "100%" }}
                options={[
                  { value: "literal", label: "精确" },
                  { value: "prefixed", label: "前缀" },
                ]}
              />
            </div>
          </div>
        </div>
      </Modal>
    </div>
  );
}

function InfoCell({
  label,
  value,
  mono,
  tone,
}: {
  label: string;
  value: string;
  mono?: boolean;
  tone?: "warn" | "danger";
}) {
  const toneCls =
    tone === "danger"
      ? "text-danger"
      : tone === "warn"
        ? "text-warning"
        : "text-content";
  return (
    <div className="rounded-lg border border-line-subtle bg-surface-panel p-2.5">
      <div className="text-[11px] text-content-muted">{label}</div>
      <div
        className={`truncate text-sm ${toneCls} ${mono ? "font-mono text-xs" : ""}`}
        title={value}
      >
        {value}
      </div>
    </div>
  );
}

function fmtBytes(n: number): string {
  if (!n || n < 0) return "—";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}
