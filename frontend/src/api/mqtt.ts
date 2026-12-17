import { http } from "./client";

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
