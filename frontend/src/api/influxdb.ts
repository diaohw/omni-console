import { http } from "./client";

export type InfluxHealth = {
  name?: string;
  message?: string;
  status?: string;
  version?: string;
  commit?: string;
  checks?: unknown[];
};

export type InfluxOverview = {
  name: string;
  version: string;
  commit: string;
  status: string;
  message: string;
  org: string;
  bucketCount: number;
  userBuckets: number;
  systemBuckets: number;
  finiteRetention: number;
};

export type InfluxBucketStat = {
  id: string;
  orgId: string;
  type: string;
  name: string;
  description: string;
  retentionSeconds: number;
  createdAt: string;
};

export type InfluxSchema = {
  measurement: string;
  fields: string[];
  tags: string[];
};

export type InfluxQueryResult = {
  columns: string[];
  rows: Record<string, string | number | boolean | null>[];
  rowCount: number;
  durationMs: number;
};

export type InfluxCreateBucketReq = {
  name: string;
  retentionSeconds: number;
  description?: string;
};

export type InfluxWriteReq = {
  bucket: string;
  data: string;
  precision: string;
};

export type InfluxDeleteReq = {
  bucket: string;
  start: string;
  stop: string;
  predicate?: string;
};

/**
 * InfluxDB 后端查询最长允许 60s，这里给读请求更宽裕的客户端超时。
 * 这类长查询的超时/失败只属于当前连接的业务结果，不应触发全局「引擎不可用」。
 */
const INFLUX_READ_OPTIONS = { timeout: 120_000, skipEngineFailure: true } as const;

export async function influxOverview(connId: string): Promise<InfluxOverview> {
  const { data } = await http.get<InfluxOverview>(`/influxdb/${connId}/overview`);
  return data;
}

export async function influxHealth(connId: string): Promise<InfluxHealth> {
  const { data } = await http.get<InfluxHealth>(`/influxdb/${connId}/health`);
  return data;
}

export async function influxBuckets(connId: string): Promise<InfluxBucketStat[]> {
  const { data } = await http.get<InfluxBucketStat[]>(`/influxdb/${connId}/buckets`);
  return data;
}

export async function influxCreateBucket(
  connId: string,
  req: InfluxCreateBucketReq
): Promise<{ ok: boolean }> {
  const { data } = await http.post<{ ok: boolean }>(`/influxdb/${connId}/buckets`, req);
  return data;
}

export async function influxMeasurements(connId: string, bucket: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/influxdb/${connId}/measurements`, {
    params: { bucket },
    ...INFLUX_READ_OPTIONS,
  });
  return data;
}

export async function influxSchema(
  connId: string,
  bucket: string,
  measurement: string
): Promise<InfluxSchema> {
  const { data } = await http.get<InfluxSchema>(`/influxdb/${connId}/schema`, {
    params: { bucket, measurement },
    ...INFLUX_READ_OPTIONS,
  });
  return data;
}

export async function influxQuery(connId: string, query: string): Promise<InfluxQueryResult> {
  const { data } = await http.post<InfluxQueryResult>(
    `/influxdb/${connId}/query`,
    { query },
    INFLUX_READ_OPTIONS
  );
  return data;
}

export async function influxWrite(
  connId: string,
  req: InfluxWriteReq
): Promise<{ ok: boolean }> {
  const { data } = await http.post<{ ok: boolean }>(`/influxdb/${connId}/write`, req);
  return data;
}

export async function influxDelete(
  connId: string,
  req: InfluxDeleteReq
): Promise<{ ok: boolean }> {
  const { data } = await http.post<{ ok: boolean }>(`/influxdb/${connId}/delete`, req);
  return data;
}
