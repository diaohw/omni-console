import { http } from "./client";

export type EsIndexStat = {
  name: string;
  health?: string;
  status?: string;
  pri: number;
  rep: number;
  docsCount: number;
  storeSize: number;
};

export type EsClusterSummary = {
  clusterName: string;
  version: string;
  nodeName: string;
  status: string;
  nodes: number;
  dataNodes: number;
  activeShards: number;
  unassigned: number;
  indexCount: number;
  docsCount: number;
  storeSize: number;
};

export async function esHealth(id: string): Promise<Record<string, unknown>> {
  const { data } = await http.get<Record<string, unknown>>(`/es/${id}/health`);
  return data;
}

export async function esIndices(id: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/es/${id}/indices`);
  return data;
}

export async function esIndexStats(id: string): Promise<EsIndexStat[]> {
  const { data } = await http.get<EsIndexStat[]>(`/es/${id}/index-stats`);
  return data;
}

export async function esOverview(id: string): Promise<EsClusterSummary> {
  const { data } = await http.get<EsClusterSummary>(`/es/${id}/overview`);
  return data;
}

export async function esMapping(
  id: string,
  index: string
): Promise<Record<string, unknown>> {
  const { data } = await http.get<Record<string, unknown>>(`/es/${id}/mapping`, {
    params: { index },
  });
  return data;
}

export async function esSearch(
  id: string,
  index: string,
  query: string
): Promise<Record<string, unknown>> {
  const { data } = await http.post<Record<string, unknown>>(`/es/${id}/search`, {
    index,
    query,
  });
  return data;
}

/** 结构化查询条件：字段 + 操作 + 值，DSL 由引擎拼装。 */
export type EsCondition = {
  field: string;
  op: string;
  value: string;
};

export type EsHit = {
  _id: string;
  _index: string;
  _score?: number;
  _source?: Record<string, unknown>;
};

export type EsQueryResult = {
  took?: number;
  hits?: {
    total?: { value?: number } | number;
    hits?: EsHit[];
  };
  /** 引擎本次拼出来的查询体，用于「查看 DSL」 */
  _query?: Record<string, unknown>;
};

export async function esQuery(
  id: string,
  params: {
    index: string;
    conditions: EsCondition[];
    logic: "and" | "or";
    from: number;
    size: number;
  }
): Promise<EsQueryResult> {
  const { data } = await http.post<EsQueryResult>(`/es/${id}/query`, params);
  return data;
}

export async function esCreateIndex(
  id: string,
  params: { name: string; shards: number; replicas: number }
): Promise<void> {
  await http.post(`/es/${id}/create-index`, params);
}

export async function esDeleteDocs(
  id: string,
  index: string,
  ids: string[]
): Promise<number> {
  const { data } = await http.post<{ deleted?: number }>(`/es/${id}/delete-docs`, {
    index,
    ids,
  });
  return data?.deleted ?? 0;
}

export async function esIndexDoc(
  id: string,
  index: string,
  doc: string,
  docId?: string
): Promise<void> {
  await http.post(`/es/${id}/index`, { index, doc, id: docId ?? "" });
}

export async function esDeleteDoc(
  id: string,
  index: string,
  docId: string
): Promise<void> {
  await http.post(`/es/${id}/delete`, { index, id: docId });
}
