import { http } from "./client";

export interface TopicInfo {
  name: string;
  partitions: number;
}

export interface KafkaMessage {
  topic: string;
  partition: number;
  offset: number;
  key: string;
  value: string;
  timestamp: number;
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
  offset = 0,
  limit = 50
): Promise<KafkaMessage[]> {
  const { data } = await http.get<KafkaMessage[]>(`/kafka/${id}/messages`, {
    params: { topic, offset, limit },
  });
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
