import { http } from "./client";
import type { BatchJob } from "./batch";

export type RmqRow = Record<string, unknown>;

// ---------- 概览 / 拓扑列表 ----------

export async function rmqOverview(id: string): Promise<Record<string, unknown>> {
  const { data } = await http.get<Record<string, unknown>>(`/rabbitmq/${id}/overview`);
  return data;
}

export async function rmqConnections(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/connections`);
  return data;
}

export async function rmqChannels(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/channels`);
  return data;
}

export async function rmqVhosts(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/vhosts`);
  return data;
}

export async function rmqExchanges(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/exchanges`);
  return data;
}

export async function rmqQueues(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/queues`);
  return data;
}

export async function rmqBindings(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/bindings`);
  return data;
}

// ---------- 交换机 ----------

export interface ExchangeCreateBody {
  vhost: string;
  name: string;
  type: string;
  durable: boolean;
  autoDelete: boolean;
  internal: boolean;
  arguments: Record<string, unknown>;
}

export async function rmqCreateExchange(id: string, body: ExchangeCreateBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/exchanges`, body);
}

export async function rmqDeleteExchange(
  id: string,
  vhost: string,
  name: string,
  ifUnused: boolean
): Promise<void> {
  await http.delete(`/rabbitmq/${id}/exchanges`, { params: { vhost, name, ifUnused } });
}

// ---------- 队列 ----------

export interface QueueCreateBody {
  vhost: string;
  name: string;
  durable: boolean;
  autoDelete: boolean;
  exclusive: boolean;
  arguments: Record<string, unknown>;
}

export async function rmqCreateQueue(id: string, body: QueueCreateBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/queues`, body);
}

export async function rmqDeleteQueue(
  id: string,
  vhost: string,
  name: string,
  ifEmpty: boolean,
  ifUnused: boolean
): Promise<void> {
  await http.delete(`/rabbitmq/${id}/queues`, { params: { vhost, name, ifEmpty, ifUnused } });
}

export async function rmqPurgeQueue(id: string, vhost: string, name: string): Promise<void> {
  await http.post(`/rabbitmq/${id}/queues/purge`, {}, { params: { vhost, name } });
}

// ---------- 绑定 ----------

export interface BindingCreateBody {
  vhost: string;
  source: string;
  destType: "q" | "e";
  destination: string;
  routingKey: string;
  arguments: Record<string, unknown>;
}

export async function rmqCreateBinding(id: string, body: BindingCreateBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/bindings`, body);
}

export async function rmqDeleteBinding(
  id: string,
  vhost: string,
  source: string,
  destType: string,
  destination: string,
  props: string
): Promise<void> {
  await http.delete(`/rabbitmq/${id}/bindings`, {
    params: { vhost, source, destType, destination, props },
  });
}

// ---------- 连接 / 通道 ----------

export async function rmqCloseConnection(id: string, name: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/connections/${encodeURIComponent(name)}`);
}

export async function rmqCloseChannel(id: string, name: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/channels/${encodeURIComponent(name)}`);
}

// ---------- 消息浏览 / 发布 ----------

export async function rmqGetMessages(
  id: string,
  vhost: string,
  queue: string,
  ackmode: string,
  count = 10
): Promise<RmqRow[]> {
  const { data } = await http.post<RmqRow[]>(`/rabbitmq/${id}/messages`, {
    vhost,
    queue,
    ackmode,
    count,
  });
  return data;
}

export async function rmqPublish(
  id: string,
  vhost: string,
  exchange: string,
  routingKey: string,
  payload: string,
  properties: Record<string, unknown> = {}
): Promise<void> {
  await http.post(`/rabbitmq/${id}/publish`, { vhost, exchange, routingKey, payload, properties });
}

export interface RmqBatchReq {
  vhost: string;
  exchange: string;
  routingKey: string;
  payload: string;
  properties: Record<string, unknown>;
  count: number;
  rate?: number;
}

export async function rmqStartBatch(
  id: string,
  req: RmqBatchReq
): Promise<BatchJob> {
  const { data } = await http.post<BatchJob>(`/rabbitmq/${id}/publish/batch`, req);
  return data;
}

export async function rmqGetBatch(id: string, job: string): Promise<BatchJob> {
  const { data } = await http.get<BatchJob>(`/rabbitmq/${id}/publish/batch/${job}`);
  return data;
}

export async function rmqCancelBatch(id: string, job: string): Promise<void> {
  await http.post(`/rabbitmq/${id}/publish/batch/${job}/cancel`);
}

// ---------- administrator：用户 / 权限 / 策略 / 参数 / 定义 ----------

export async function rmqUsers(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/users`);
  return data;
}

export async function rmqPermissions(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/permissions`);
  return data;
}

export async function rmqPolicies(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/policies`);
  return data;
}

export async function rmqParameters(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/parameters`);
  return data;
}

export async function rmqGlobalParameters(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/global-parameters`);
  return data;
}

export interface VhostBody {
  name: string;
  description: string;
  tags: string;
  tracing: boolean;
}

export interface UserBody {
  name: string;
  password: string;
  tags: string;
}

export interface PermissionBody {
  vhost: string;
  user: string;
  configure: string;
  write: string;
  read: string;
}

export interface PolicyBody {
  vhost: string;
  name: string;
  pattern: string;
  applyTo: string;
  priority: number;
  definition: Record<string, unknown>;
}

export interface ParameterBody {
  component: string;
  vhost: string;
  name: string;
  value: unknown;
}

export interface GlobalParameterBody {
  name: string;
  value: unknown;
}

export async function rmqUpsertVhost(id: string, body: VhostBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/vhosts`, body);
}

export async function rmqDeleteVhost(id: string, name: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/vhosts`, { params: { name } });
}

export async function rmqUpsertUser(id: string, body: UserBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/users`, body);
}

export async function rmqDeleteUser(id: string, name: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/users`, { params: { name } });
}

export async function rmqGrantPermission(id: string, body: PermissionBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/permissions`, body);
}

export async function rmqRevokePermission(id: string, vhost: string, user: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/permissions`, { params: { vhost, user } });
}

export async function rmqUpsertPolicy(id: string, body: PolicyBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/policies`, body);
}

export async function rmqDeletePolicy(id: string, vhost: string, name: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/policies`, { params: { vhost, name } });
}

export async function rmqUpsertParameter(id: string, body: ParameterBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/parameters`, body);
}

export async function rmqDeleteParameter(
  id: string,
  component: string,
  vhost: string,
  name: string
): Promise<void> {
  await http.delete(`/rabbitmq/${id}/parameters`, { params: { component, vhost, name } });
}

export async function rmqUpsertGlobalParameter(id: string, body: GlobalParameterBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/global-parameters`, body);
}

export async function rmqDeleteGlobalParameter(id: string, name: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/global-parameters`, { params: { name } });
}

// ---------- 次级管理对象：主题权限 / 运维策略 / 用户限额 ----------

export async function rmqTopicPermissions(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/topic-permissions`);
  return data;
}

export interface TopicPermissionBody {
  vhost: string;
  user: string;
  exchange: string;
  write: string;
  read: string;
}

export async function rmqUpsertTopicPermission(id: string, body: TopicPermissionBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/topic-permissions`, body);
}

export async function rmqDeleteTopicPermission(id: string, vhost: string, user: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/topic-permissions`, { params: { vhost, user } });
}

export async function rmqOperatorPolicies(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/operator-policies`);
  return data;
}

export interface OperatorPolicyBody {
  vhost: string;
  name: string;
  pattern: string;
  applyTo: string;
  priority: number;
  definition: Record<string, unknown>;
}

export async function rmqUpsertOperatorPolicy(id: string, body: OperatorPolicyBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/operator-policies`, body);
}

export async function rmqDeleteOperatorPolicy(id: string, vhost: string, name: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/operator-policies`, { params: { vhost, name } });
}

export async function rmqUserLimits(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/user-limits`);
  return data;
}

export interface UserLimitBody {
  user: string;
  type: string;
  value: number;
}

export async function rmqUpsertUserLimit(id: string, body: UserLimitBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/user-limits`, body);
}

export async function rmqDeleteUserLimit(id: string, user: string, type: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/user-limits`, { params: { user, type } });
}

export async function rmqVhostLimits(id: string): Promise<RmqRow[]> {
  const { data } = await http.get<RmqRow[]>(`/rabbitmq/${id}/vhost-limits`);
  return data;
}

export interface VhostLimitBody {
  vhost: string;
  type: string;
  value: number;
}

export async function rmqUpsertVhostLimit(id: string, body: VhostLimitBody): Promise<void> {
  await http.post(`/rabbitmq/${id}/vhost-limits`, body);
}

export async function rmqDeleteVhostLimit(id: string, vhost: string, type: string): Promise<void> {
  await http.delete(`/rabbitmq/${id}/vhost-limits`, { params: { vhost, type } });
}

/** 导出集群定义，返回可下载的 Blob。 */
export async function rmqExportDefinitions(id: string): Promise<Blob> {
  const res = await http.get<Blob>(`/rabbitmq/${id}/definitions`, { responseType: "blob" });
  return res.data;
}

/** 导入集群定义（合并到现有定义）。 */
export async function rmqImportDefinitions(id: string, body: unknown): Promise<void> {
  await http.post(`/rabbitmq/${id}/definitions`, body);
}

// 页面侧聚合入口，便于以 rmq.xxx 形式调用。
export const rmq = {
  overview: rmqOverview,
  connections: rmqConnections,
  channels: rmqChannels,
  vhosts: rmqVhosts,
  exchanges: rmqExchanges,
  queues: rmqQueues,
  bindings: rmqBindings,
  createExchange: rmqCreateExchange,
  deleteExchange: rmqDeleteExchange,
  createQueue: rmqCreateQueue,
  deleteQueue: rmqDeleteQueue,
  purgeQueue: rmqPurgeQueue,
  createBinding: rmqCreateBinding,
  deleteBinding: rmqDeleteBinding,
  closeConnection: rmqCloseConnection,
  closeChannel: rmqCloseChannel,
  getMessages: rmqGetMessages,
  publish: rmqPublish,
  startBatch: rmqStartBatch,
  getBatch: rmqGetBatch,
  cancelBatch: rmqCancelBatch,
  users: rmqUsers,
  permissions: rmqPermissions,
  policies: rmqPolicies,
  parameters: rmqParameters,
  globalParameters: rmqGlobalParameters,
  upsertVhost: rmqUpsertVhost,
  deleteVhost: rmqDeleteVhost,
  upsertUser: rmqUpsertUser,
  deleteUser: rmqDeleteUser,
  grantPermission: rmqGrantPermission,
  revokePermission: rmqRevokePermission,
  upsertPolicy: rmqUpsertPolicy,
  deletePolicy: rmqDeletePolicy,
  upsertParameter: rmqUpsertParameter,
  deleteParameter: rmqDeleteParameter,
  upsertGlobalParameter: rmqUpsertGlobalParameter,
  deleteGlobalParameter: rmqDeleteGlobalParameter,
  topicPermissions: rmqTopicPermissions,
  upsertTopicPermission: rmqUpsertTopicPermission,
  deleteTopicPermission: rmqDeleteTopicPermission,
  operatorPolicies: rmqOperatorPolicies,
  upsertOperatorPolicy: rmqUpsertOperatorPolicy,
  deleteOperatorPolicy: rmqDeleteOperatorPolicy,
  userLimits: rmqUserLimits,
  upsertUserLimit: rmqUpsertUserLimit,
  deleteUserLimit: rmqDeleteUserLimit,
  vhostLimits: rmqVhostLimits,
  upsertVhostLimit: rmqUpsertVhostLimit,
  deleteVhostLimit: rmqDeleteVhostLimit,
  exportDefinitions: rmqExportDefinitions,
  importDefinitions: rmqImportDefinitions,
};
