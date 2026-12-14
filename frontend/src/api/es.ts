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

export async function esIndexDoc(
  id: string,
  index: string,
  doc: string
): Promise<void> {
  await http.post(`/es/${id}/index`, { index, doc });
}

export async function esDeleteDoc(
  id: string,
  index: string,
  docId: string
): Promise<void> {
  await http.post(`/es/${id}/delete`, { index, id: docId });
}
