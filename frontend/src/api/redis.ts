import { http } from "./client";

export interface ZMember {
  member: string;
  score: number;
}

export interface KeyValue {
  key: string;
  type: string;
  ttl: number; // -1 永不过期，-2 不存在
  value: unknown;
}

export interface RedisDB {
  db: number;
  keys: number;
}

/** 所有键级接口都可带 db，指定在哪个库里操作；不传则用连接自身的默认库。 */
function withDb(params: Record<string, unknown>, db?: string) {
  return db === undefined || db === "" ? params : { ...params, db };
}

export async function listDatabases(id: string): Promise<RedisDB[]> {
  const { data } = await http.get<RedisDB[]>(`/redis/${id}/databases`);
  return data;
}

export async function listKeys(
  id: string,
  pattern = "*",
  type = "",
  db?: string
): Promise<string[]> {
  const { data } = await http.get<string[]>(`/redis/${id}/keys`, {
    params: withDb({ pattern, type }, db),
  });
  return data;
}

export async function getValue(id: string, key: string, db?: string): Promise<KeyValue> {
  const { data } = await http.get<KeyValue>(`/redis/${id}/value`, {
    params: withDb({ key }, db),
  });
  return data;
}

export async function execRedis(
  id: string,
  args: string[],
  db?: string
): Promise<{ result: unknown }> {
  const { data } = await http.post<{ result: unknown }>(`/redis/${id}/exec`, { args }, {
    params: withDb({}, db),
  });
  return data;
}

export async function deleteKey(
  id: string,
  key: string,
  db?: string
): Promise<{ deleted: number }> {
  const { data } = await http.delete<{ deleted: number }>(`/redis/${id}/key`, {
    params: withDb({ key }, db),
  });
  return data;
}

export async function expireKey(
  id: string,
  key: string,
  ttl: number,
  db?: string
): Promise<void> {
  await http.post(`/redis/${id}/expire`, { key, ttl }, { params: withDb({}, db) });
}

export async function setKeyValue(
  id: string,
  key: string,
  type: string,
  value: unknown,
  db?: string
): Promise<void> {
  await http.post(`/redis/${id}/set`, { key, type, value }, { params: withDb({}, db) });
}

export async function getKeySize(id: string, key: string, db?: string): Promise<number> {
  const { data } = await http.get<{ size: number }>(`/redis/${id}/size`, {
    params: withDb({ key }, db),
  });
  return data.size;
}

export async function renameKey(
  id: string,
  oldKey: string,
  newKey: string,
  db?: string
): Promise<void> {
  await http.post(`/redis/${id}/rename`, { oldKey, newKey }, { params: withDb({}, db) });
}

export async function getInfo(
  id: string,
  section = ""
): Promise<Record<string, string>> {
  const { data } = await http.get<Record<string, string>>(`/redis/${id}/info`, {
    params: { section },
  });
  return data;
}

export interface KeyDetail {
  encoding: string;
  memory: number;
  idle: number;
}

export async function getKeyDetail(id: string, key: string, db?: string): Promise<KeyDetail> {
  const { data } = await http.get<KeyDetail>(`/redis/${id}/detail`, {
    params: withDb({ key }, db),
  });
  return data;
}

export interface SlowLogEntry {
  id: number;
  time: number;
  duration: number;
  args: string[];
}

export async function getSlowLog(id: string, count = 10): Promise<SlowLogEntry[]> {
  const { data } = await http.get<SlowLogEntry[]>(`/redis/${id}/slowlog`, {
    params: { count },
  });
  return data;
}