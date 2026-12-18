import { http } from "./client";

export interface TopicInfo {
  name: string;
  partitions: number;
  internal: boolean;
}

export interface TopicStat {
  topic: string;
  partitions: number;
  replicas: number;
  messages: number;
  internal: boolean;
}

export interface PartitionAssignment {
  topic: string;
  partition: number;
  replicas: number[];
  current: number[];
}

export async function getTopicStats(id: string): Promise<TopicStat[]> {
  const { data } = await http.get<TopicStat[]>(`/kafka/${id}/topicstats`);
  return data;
}

export async function reassignPartitions(
  id: string,
  req: { topic: string; assignments?: PartitionAssignment[]; dryRun?: boolean }
): Promise<{ assignments: PartitionAssignment[]; dryRun: boolean }> {
  const { data } = await http.post(`/kafka/${id}/topics/reassign`, req);
  return data;
}

export async function electLeaders(
  id: string,
  req: { topic: string; partitions?: number[]; preferred?: boolean }
): Promise<{ partitions: string[]; error?: string }> {
  const { data } = await http.post(`/kafka/${id}/topics/elect`, req);
  return data;
}

export async function batchDeleteTopics(
  id: string,
  topics: string[]
): Promise<{ deleted: string[]; failed: Record<string, string> }> {
  const { data } = await http.post(`/kafka/${id}/topics/batchdelete`, { topics });
  return data;
}

export interface PartitionHealth {
  topic: string;
  partition: number;
  leader: number;
  replicas: number[];
  isr: number[];
  offline: boolean;
}

export interface ClusterHealth {
  totalPartitions: number;
  underReplicated: PartitionHealth[];
  offline: PartitionHealth[];
  isrShrunk: PartitionHealth[];
}

export interface BrokerConfig {
  broker: number;
  key: string;
  value: string;
  source: string;
  readOnly: boolean;
  sensitive: boolean;
}

export interface LogDir {
  broker: number;
  path: string;
  total: number;
  free: number;
  used: number;
}

export interface ACLRule {
  principal: string;
  host: string;
  resourceType: string;
  resourceName: string;
  operation: string;
  permission: string;
  pattern: string;
}

export interface ACLRequest {
  principal: string;
  host?: string;
  resourceType: "topic" | "group" | "cluster";
  resourceName?: string;
  operation: string;
  permission: "allow" | "deny";
  pattern?: "literal" | "prefixed";
}

export async function getClusterHealth(id: string): Promise<ClusterHealth> {
  const { data } = await http.get<ClusterHealth>(`/kafka/${id}/health`);
  return data;
}

export async function getBrokerConfigs(id: string, brokers: number[]): Promise<BrokerConfig[]> {
  const qs = brokers.map((b) => `broker=${b}`).join("&");
  const { data } = await http.get<BrokerConfig[]>(
    `/kafka/${id}/brokerconfigs${qs ? `?${qs}` : ""}`
  );
  return data;
}

export async function alterBrokerConfigs(
  id: string,
  broker: number,
  configs: { name: string; value: string | null }[]
): Promise<void> {
  await http.post(`/kafka/${id}/brokerconfigs`, { broker, configs });
}

export async function getLogDirs(id: string): Promise<LogDir[]> {
  const { data } = await http.get<LogDir[]>(`/kafka/${id}/logdirs`);
  return data;
}

export async function getACLs(id: string): Promise<ACLRule[]> {
  const { data } = await http.get<ACLRule[]>(`/kafka/${id}/acls`);
  return data;
}

export async function createACL(id: string, req: ACLRequest): Promise<void> {
  await http.post(`/kafka/${id}/acls`, req);
}

export async function deleteACL(id: string, req: ACLRequest): Promise<void> {
  await http.delete(`/kafka/${id}/acls`, { data: req });
}

export interface SchemaSubject {
  subject: string;
  versions: number[];
}

export interface SchemaVersion {
  subject: string;
  version: number;
  id: number;
  schemaType: string;
  schema: string;
}

export async function getSubjects(id: string): Promise<SchemaSubject[]> {
  const { data } = await http.get<SchemaSubject[]>(`/kafka/${id}/subjects`);
  return data;
}

export async function getSubjectSchema(
  id: string,
  subject: string,
  version = "latest"
): Promise<SchemaVersion> {
  const { data } = await http.get<SchemaVersion>(`/kafka/${id}/subject`, {
    params: { subject, version },
  });
  return data;
}

export async function registerSchema(
  id: string,
  req: { subject: string; schemaType: string; schema: string }
): Promise<{ id: number }> {
  const { data } = await http.post(`/kafka/${id}/subjects`, req);
  return data;
}

export async function deleteSubject(
  id: string,
  subject: string,
  permanent = false
): Promise<void> {
  await http.delete(`/kafka/${id}/subjects`, { params: { subject, permanent: permanent ? 1 : 0 } });
}

export interface SimRequest {
  topics: string[];
  groups?: string[];
  count: number;
  rate?: number;
  keyTemplate?: string;
  valueTemplate?: string;
  headers?: Record<string, string>;
  partition?: number;
}

export interface SimTopicResult {
  topic: string;
  sent: number;
  failed: number;
  err?: string;
}

export interface SimGroupLag {
  group: string;
  topic: string;
  lag: number;
}

export interface SimJob {
  id: string;
  connId: string;
  status: "running" | "done" | "cancelled" | "error";
  topics: string[];
  groups: string[];
  count: number;
  total: number;
  rate: number;
  sent: number;
  failed: number;
  byTopic: SimTopicResult[];
  baseline: SimGroupLag[];
  final: SimGroupLag[];
  err?: string;
  startedAt: string;
  finishedAt?: string;
}

export async function startSim(id: string, req: SimRequest): Promise<SimJob> {
  const { data } = await http.post<SimJob>(`/kafka/${id}/produce/sim`, req);
  return data;
}

export async function getSim(id: string, job: string): Promise<SimJob> {
  const { data } = await http.get<SimJob>(`/kafka/${id}/produce/sim/${job}`);
  return data;
}

export async function cancelSim(id: string, job: string): Promise<void> {
  await http.post(`/kafka/${id}/produce/sim/${job}/cancel`);
}

/** 模拟发送任务是否已到终态。 */
export function simTerminal(job: SimJob): boolean {
  return job.status === "done" || job.status === "cancelled" || job.status === "error";
}

/**
 * 模拟发送任务进度 SSE 地址。后端在进度 tick 与终态时推送 snapshot 事件，
 * 替代前端每秒轮询。EventSource 带不了请求头，cluster 模式用 ?token= 兜底。
 */
export function simStreamUrl(id: string, job: string): string {
  const isTauri =
    typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
  const base = isTauri ? "http://127.0.0.1:18000/api" : `${location.origin}/api`;
  const qs = new URLSearchParams();
  const token = localStorage.getItem("omni.auth.token");
  if (token) qs.set("token", token);
  const q = qs.toString();
  return `${base}/kafka/${id}/produce/sim/${job}/stream${q ? `?${q}` : ""}`;
}

/**
 * 打开模拟发送任务进度 SSE，逐帧回调快照；返回关闭函数。
 * 替代原先每秒 GET 轮询。连接异常时浏览器自动重连，此处兜底关闭避免泄漏。
 */
export function openSimStream(
  id: string,
  job: string,
  onSnapshot: (job: SimJob) => void
): () => void {
  const es = new EventSource(simStreamUrl(id, job));
  const handler = (ev: MessageEvent) => {
    try {
      onSnapshot(JSON.parse(ev.data) as SimJob);
    } catch {
      /* 丢弃无法解析的帧 */
    }
  };
  es.addEventListener("snapshot", handler);
  es.onerror = () => es.close();
  return () => es.close();
}

/**
 * 等待模拟发送任务到达终态，返回最终快照；期间逐帧回调 onSnapshot 刷新进度。
 * 供循环发送每一轮内部等待任务结束使用，全程走 SSE，不再轮询 GET。
 */
export function awaitSimTerminal(
  id: string,
  job: string,
  onSnapshot: (job: SimJob) => void
): Promise<SimJob> {
  return new Promise((resolve) => {
    let last: SimJob | null = null;
    const close = openSimStream(id, job, (cur) => {
      last = cur;
      onSnapshot(cur);
      if (simTerminal(cur)) {
        close();
        resolve(cur);
      }
    });
    // 兜底：SSE 意外断开且尚未拿到终态帧时，按最后快照结束等待，避免永久挂起
    window.setTimeout(() => {
      if (last) {
        close();
        resolve(last);
      }
    }, 30_000);
  });
}

export interface KafkaMessage {
  topic: string;
  partition: number;
  offset: number;
  key: string;
  value: string;
  timestamp: number;
  headers: { key: string; value: string }[];
}

export async function listTopics(id: string): Promise<TopicInfo[]> {
  const { data } = await http.get<TopicInfo[]>(`/kafka/${id}/topics`);
  return data;
}

export async function listGroups(id: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/kafka/${id}/groups`);
  return data;
}

export async function listMessages(
  id: string,
  topic: string,
  opts: {
    offset?: number;
    limit?: number;
    timestamp?: number;
    partition?: number;
    /** asc：从 offset 往后读；desc：取最近 limit 条并按时间倒序 */
    order?: "asc" | "desc";
    /** desc 下翻更早一页：只取时间戳早于该毫秒值的消息 */
    before?: number;
  } = {}
): Promise<KafkaMessage[]> {
  const { data } = await http.get<KafkaMessage[]>(`/kafka/${id}/messages`, {
    params: { topic, offset: opts.offset ?? 0, limit: opts.limit ?? 50, ...opts },
  });
  return data;
}

/**
 * 实时接收（tail）的 SSE 地址。后端用专用 consumer 从「当前末尾」开始消费，
 * 只推送打开之后写入的消息；断线由浏览器 EventSource 自动重连。
 *
 * EventSource 带不了请求头，cluster 模式用 ?token= 兜底（后端已支持）。
 */
export function messagesStreamUrl(
  id: string,
  topic: string,
  partition?: number
): string {
  const isTauri =
    typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
  const base = isTauri ? "http://127.0.0.1:18000/api" : `${location.origin}/api`;
  const qs = new URLSearchParams({ topic });
  if (partition !== undefined) qs.set("partition", String(partition));
  const token = localStorage.getItem("omni.auth.token");
  if (token) qs.set("token", token);
  return `${base}/kafka/${id}/messages/stream?${qs.toString()}`;
}

export interface SearchResult {
  messages: KafkaMessage[];
  scanned: number;
  truncated: boolean;
}

export async function searchMessages(
  id: string,
  params: { topic: string; q: string; field?: string; limit?: number; maxScan?: number }
): Promise<SearchResult> {
  const { data } = await http.get<SearchResult>(`/kafka/${id}/messages/search`, { params });
  return data;
}

export interface PartitionInfo {
  partition: number;
  leader: number;
  replicas: number[];
  isr: number[];
  endOffset: number;
}

export interface GroupLag {
  group: string;
  topic: string;
  partition: number;
  offset: number;
  lag: number;
}

export async function listPartitions(id: string, topic: string): Promise<PartitionInfo[]> {
  const { data } = await http.get<PartitionInfo[]>(`/kafka/${id}/partitions`, {
    params: { topic },
  });
  return data;
}

export async function produceMessage(
  id: string,
  topic: string,
  key: string,
  value: string
): Promise<void> {
  await http.post(`/kafka/${id}/produce`, { topic, key, value });
}

export async function listGroupLags(id: string, group: string): Promise<GroupLag[]> {
  const { data } = await http.get<GroupLag[]>(`/kafka/${id}/grouplags`, {
    params: { group },
  });
  return data;
}

export interface BrokerInfo {
  nodeId: number;
  host: string;
  port: number;
  rack: string;
  controller: boolean;
}

export interface ClusterInfo {
  clusterId: string;
  controller: number;
  brokers: BrokerInfo[];
  bootstrap: string[];
  topicCount: number;
  zookeeper: string;
}

export interface GroupMember {
  group: string;
  state: string;
  memberId: string;
  instanceId: string;
  clientId: string;
  clientHost: string;
  topics: string[];
  partitions: string[];
  protocol: string;
  protocolType: string;
  memberCount: number;
  coordinator: number;
}

export async function importGroupOffsets(
  id: string,
  req: { group: string; rows: { topic: string; partition: number; offset: number }[]; dryRun?: boolean }
): Promise<OffsetResetResult[]> {
  const { data } = await http.post<OffsetResetResult[]>(`/kafka/${id}/groups/offsets/import`, req);
  return data;
}

export async function cleanEmptyGroups(
  id: string,
  dryRun = false
): Promise<{ groups: string[]; dryRun?: boolean; error?: string }> {
  const { data } = await http.post(`/kafka/${id}/groups/clean`, null, { params: { dryRun: dryRun ? 1 : 0 } });
  return data;
}

export async function getCluster(id: string): Promise<ClusterInfo> {
  const { data } = await http.get<ClusterInfo>(`/kafka/${id}/cluster`);
  return data;
}

export async function createTopic(
  id: string,
  name: string,
  partitions: number,
  replicationFactor: number
): Promise<void> {
  await http.post(`/kafka/${id}/topics`, { name, partitions, replicationFactor });
}

export async function deleteTopic(id: string, topic: string): Promise<void> {
  await http.delete(`/kafka/${id}/topics`, { params: { topic } });
}

export async function listGroupMembers(id: string): Promise<GroupMember[]> {
  const { data } = await http.get<GroupMember[]>(`/kafka/${id}/groupmembers`);
  return data;
}

export async function deleteGroup(id: string, group: string): Promise<void> {
  await http.delete(`/kafka/${id}/groups`, { params: { group } });
}

export type ResetStrategy = "earliest" | "latest" | "offset" | "timestamp";

export interface OffsetResetResult {
  topic: string;
  partition: number;
  from: number;
  to: number;
}

export async function resetGroupOffsets(
  id: string,
  req: {
    group: string;
    topic?: string;
    partitions?: number[];
    strategy: ResetStrategy;
    offset?: number;
    timestamp?: number;
    dryRun?: boolean;
  }
): Promise<OffsetResetResult[]> {
  const { data } = await http.post<OffsetResetResult[]>(`/kafka/${id}/groups/offsets`, req);
  return data;
}

export interface RecordTrim {
  topic: string;
  partition: number;
  lowWatermark: number;
}

export async function deleteRecords(
  id: string,
  req: { topic: string; upTo?: Record<string, number>; toEnd?: boolean; dryRun?: boolean }
): Promise<RecordTrim[]> {
  const { data } = await http.post<RecordTrim[]>(`/kafka/${id}/deleterecords`, req);
  return data;
}

export interface TopicConfig {
  key: string;
  value: string;
  default: string;
  source: string;
  readOnly: boolean;
  sensitive: boolean;
}

export async function getTopicConfigs(id: string, topic: string): Promise<TopicConfig[]> {
  const { data } = await http.get<TopicConfig[]>(`/kafka/${id}/topicconfigs`, {
    params: { topic },
  });
  return data;
}

export async function alterTopicConfigs(
  id: string,
  topic: string,
  configs: { name: string; value: string | null }[]
): Promise<void> {
  await http.put(`/kafka/${id}/topicconfigs`, { topic, configs });
}

export async function increasePartitions(id: string, topic: string, total: number): Promise<void> {
  await http.post(`/kafka/${id}/partitions`, { topic, total });
}
