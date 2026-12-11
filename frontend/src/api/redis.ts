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
  /** string 值超过引擎读取上限时只返回前缀，此时必须按只读处理 */
  truncated?: boolean;
  /** string 为字节数；集合为总条数 */
  size?: number;
  /** string 分块读取时的起始字节偏移 */
  offset?: number;
  /** 集合当前页，从 0 开始 */
  page?: number;
  /** 集合每页条数 */
  pageSize?: number;
  /** hash/set 原始 SCAN 游标，仅诊断用 */
  cursor?: number;
  /** hash/set 下一页会话令牌，交给下一次请求 */
  token?: string;
  /** hash/set 整表分页会话号，翻页期间原样带回；换键或换每页条数会换新会话 */
  sid?: string;
  /** 前面还有页 */
  hasPrev?: boolean;
  /** 这一页来自引擎的整体内存快照 */
  cached?: boolean;
  /** 是否还有下一页/更多数据 */
  hasMore?: boolean;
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

export async function getValue(
  id: string,
  key: string,
  db?: string,
  opts?: {
    maxBytes?: number;
    offset?: number;
    page?: number;
    pageSize?: number;
    token?: string;
    sid?: string;
  }
): Promise<KeyValue> {
  const { data } = await http.get<KeyValue>(`/redis/${id}/value`, {
    params: withDb(
      {
        key,
        ...(opts?.maxBytes ? { maxBytes: opts.maxBytes } : {}),
        ...(opts?.offset ? { offset: opts.offset } : {}),
        ...(opts?.page ? { page: opts.page } : {}),
        ...(opts?.pageSize ? { pageSize: opts.pageSize } : {}),
        ...(opts?.token ? { token: opts.token } : {}),
        ...(opts?.sid ? { sid: opts.sid } : {}),
      },
      db
    ),
  });
  return data;
}

/** 值搜索的一条命中记录 */
export interface SearchHit {
  index: number;
  field?: string;
  member?: string;
  score?: number;
  value: string;
}

export interface SearchResult {
  type: string;
  keyword: string;
  total: number;
  scanned: number;
  hits: SearchHit[];
  truncated: boolean;
  elapsedMs: number;
}

/**
 * 在键的值里做子串搜索。Redis 没有值索引，引擎是逐条扫描后匹配，
 * 所以只有 limit / maxScan 范围内的结果，truncated 为真时表示结果不全。
 */
export async function searchValue(
  id: string,
  key: string,
  keyword: string,
  db?: string,
  opts?: { limit?: number; maxScan?: number }
): Promise<SearchResult> {
  const { data } = await http.post<SearchResult>(
    `/redis/${id}/search`,
    { key, keyword, limit: opts?.limit ?? 200, maxScan: opts?.maxScan ?? 5000 },
    { params: withDb({}, db) }
  );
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

export interface ElementEdit {
  key: string;
  type: string;
  /** list：元素下标（0 开始） */
  index?: number;
  /** hash：字段名 */
  field?: string;
  /** set/zset：原成员值 */
  member?: string;
  /** 新值（zset 为新成员） */
  value: string;
  /** zset：分数 */
  score?: number;
}

/** 就地改集合里的一个元素，键本身和 TTL 不变。 */
export async function setElement(id: string, edit: ElementEdit, db?: string): Promise<void> {
  await http.post(`/redis/${id}/element`, edit, { params: withDb({}, db) });
}

/** 清空引擎里这个连接的快照与分页会话（点「刷新」时调）。 */
export async function clearCache(id: string): Promise<void> {
  await http.post(`/redis/${id}/cache/clear`);
}

/** 单个元素的完整内容（列表里的那条被裁到 64 KB，编辑前要回读）。 */
export interface ElementValue {
  value: string;
  size: number;
  /** 超过引擎 8 MB 读取上限，只返回了前缀 */
  truncated: boolean;
}

export async function getElementValue(
  id: string,
  ref: { key: string; type: string; index?: number; field?: string; member?: string },
  db?: string
): Promise<ElementValue> {
  const { data } = await http.get<ElementValue>(`/redis/${id}/element`, {
    params: withDb({ ...ref }, db),
  });
  return data;
}

/** 给 hash 的字段改名：值由引擎侧搬迁，不经过 HTTP，大字段不受 8 MB 回读上限影响。 */
export async function renameHashField(
  id: string,
  key: string,
  field: string,
  newField: string,
  db?: string
): Promise<{ bytes: number }> {
  const { data } = await http.post<{ ok: boolean; bytes: number }>(
    `/redis/${id}/element/rename`,
    { key, field, newField },
    { params: withDb({}, db) }
  );
  return { bytes: data.bytes };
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