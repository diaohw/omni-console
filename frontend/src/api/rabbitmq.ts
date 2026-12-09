import { http } from "./client";

export async function rmqOverview(id: string): Promise<Record<string, unknown>> {
  const { data } = await http.get<Record<string, unknown>>(`/rabbitmq/${id}/overview`);
  return data;
}

export async function rmqExchanges(id: string): Promise<Record<string, unknown>[]> {
  const { data } = await http.get<Record<string, unknown>[]>(`/rabbitmq/${id}/exchanges`);
  return data;
}

export async function rmqQueues(id: string): Promise<Record<string, unknown>[]> {
  const { data } = await http.get<Record<string, unknown>[]>(`/rabbitmq/${id}/queues`);
  return data;
}

export async function rmqBindings(id: string): Promise<Record<string, unknown>[]> {
  const { data } = await http.get<Record<string, unknown>[]>(`/rabbitmq/${id}/bindings`);
  return data;
}

export async function rmqGetMessages(
  id: string,
  vhost: string,
  queue: string,
  count = 10
): Promise<Record<string, unknown>[]> {
  const { data } = await http.post<Record<string, unknown>[]>(`/rabbitmq/${id}/messages`, {
    vhost,
    queue,
    count,
  });
  return data;
}

export async function rmqPublish(
  id: string,
  vhost: string,
  exchange: string,
  routingKey: string,
  payload: string
): Promise<void> {
  await http.post(`/rabbitmq/${id}/publish`, { vhost, exchange, routingKey, payload });
}
