import { http } from "./client";
import type { BatchJob } from "./batch";

type Row = Record<string, unknown>;

/** 在线客户端列表 */
export async function mqttClients(id: string): Promise<Row[]> {
  const { data } = await http.get<Row[]>(`/mqtt/${id}/clients`);
  return data;
}

/** 订阅关系列表 */
export async function mqttSubscriptions(id: string): Promise<Row[]> {
  const { data } = await http.get<Row[]>(`/mqtt/${id}/subscriptions`);
  return data;
}

/** 主题列表（含保留消息与流量统计） */
export async function mqttTopics(id: string): Promise<Row[]> {
  const { data } = await http.get<Row[]>(`/mqtt/${id}/topics`);
  return data;
}

/** 向主题发布一条消息 */
export async function mqttPublish(
  id: string,
  topic: string,
  payload: string,
  qos = 0,
  retain = false
): Promise<void> {
  await http.post(`/mqtt/${id}/publish`, { topic, payload, qos, retain });
}

export interface MqttBatchReq {
  topic: string;
  payload: string;
  qos: number;
  retain: boolean;
  count: number;
  rate?: number;
}

export async function mqttStartBatch(id: string, req: MqttBatchReq): Promise<BatchJob> {
  const { data } = await http.post<BatchJob>(`/mqtt/${id}/publish/batch`, req);
  return data;
}

export async function mqttGetBatch(id: string, job: string): Promise<BatchJob> {
  const { data } = await http.get<BatchJob>(`/mqtt/${id}/publish/batch/${job}`);
  return data;
}

export async function mqttCancelBatch(id: string, job: string): Promise<void> {
  await http.post(`/mqtt/${id}/publish/batch/${job}/cancel`);
}
