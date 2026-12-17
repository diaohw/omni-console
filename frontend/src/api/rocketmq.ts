import { http } from "./client";

type Row = Record<string, unknown>;

/** 主题列表（v4 admin 经 namesrv 枚举） */
export async function rmqTopics(id: string): Promise<Row[]> {
  const { data } = await http.get<Row[]>(`/rocketmq/${id}/topics`);
  return data;
}

/** 消费组列表（v4 admin 经 broker 枚举） */
export async function rmqGroups(id: string): Promise<Row[]> {
  const { data } = await http.get<Row[]>(`/rocketmq/${id}/groups`);
  return data;
}

/** 主题的消息队列列表 */
export async function rmqQueues(id: string, topic: string): Promise<Row[]> {
  const { data } = await http.get<Row[]>(`/rocketmq/${id}/topics/${encodeURIComponent(topic)}/queues`);
  return data;
}

/** 新建主题 */
export async function rmqCreateTopic(
  id: string,
  topic: string,
  readQueue: number,
  writeQueue: number
): Promise<void> {
  await http.post(`/rocketmq/${id}/topics/create`, { topic, readQueue, writeQueue });
}

/** 删除主题 */
export async function rmqDeleteTopic(id: string, topic: string): Promise<void> {
  await http.post(`/rocketmq/${id}/topics/delete`, { topic });
}

/** 浏览到的一条消息 */
export interface RmqMessage {
  messageId: string;
  topic: string;
  tag: string;
  keys: string[];
  properties: Record<string, string>;
  body: string;
  bornTimestamp: string;
  attempt: number;
  offset: number;
}

/** 按主题拉取一批消息 */
export async function rmqMessages(
  id: string,
  group: string,
  topic: string,
  count = 10
): Promise<RmqMessage[]> {
  const { data } = await http.post<RmqMessage[]>(`/rocketmq/${id}/messages`, { group, topic, count });
  return data;
}

/** 消费组在某主题下各队列的位点与堆积 lag */
export interface RmqQueueStat {
  brokerName: string;
  queueId: number;
  consumed: number;
  brokerEnd: number;
  lag: number;
}

export async function rmqGroupStats(
  id: string,
  group: string,
  topic: string
): Promise<RmqQueueStat[]> {
  const { data } = await http.get<RmqQueueStat[]>(
    `/rocketmq/${id}/groups/${encodeURIComponent(group)}/stats`,
    { params: { topic } }
  );
  return data;
}

/** 消费组在线成员 */
export interface RmqMember {
  clientId: string;
  clientAddr: string;
  language: string;
  version: number;
}

export async function rmqGroupMembers(id: string, group: string): Promise<RmqMember[]> {
  const { data } = await http.get<RmqMember[]>(
    `/rocketmq/${id}/groups/${encodeURIComponent(group)}/members`
  );
  return data;
}

/** 重置指定队列的消费位点 */
export async function rmqResetOffset(
  id: string,
  group: string,
  topic: string,
  queueId: number,
  offset: number
): Promise<void> {
  await http.post(`/rocketmq/${id}/groups/reset`, { group, topic, queueId, offset });
}

/** 发布一条或多条消息 */
export async function rmqPublish(
  id: string,
  topic: string,
  tag: string,
  payload: string,
  count = 1
): Promise<{ sent: number }> {
  const { data } = await http.post<{ sent: number }>(`/rocketmq/${id}/publish`, {
    topic,
    tag,
    payload,
    count,
  });
  return data;
}
