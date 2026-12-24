import { http } from "./client";
import type { ConnConfig, TestResult } from "../types";

export async function listConnections(): Promise<ConnConfig[]> {
  const { data } = await http.get<ConnConfig[]>("/connections");
  return data;
}

export async function createConnection(cfg: ConnConfig): Promise<ConnConfig> {
  const { data } = await http.post<ConnConfig>("/connections", cfg);
  return data;
}

export async function updateConnection(cfg: ConnConfig): Promise<ConnConfig> {
  const { data } = await http.put<ConnConfig>(`/connections/${cfg.id}`, cfg);
  return data;
}

export async function deleteConnection(id: string): Promise<void> {
  await http.delete(`/connections/${id}`);
}

export async function testConnection(cfg: ConnConfig): Promise<TestResult> {
  const { data } = await http.post<TestResult>("/connections/test", cfg);
  return data;
}

/** 单条连接的在线状态（首页状态灯用）。known=false 表示探测超时，状态未知。 */
export interface ConnHealth {
  id: string;
  online: boolean;
  known: boolean;
}

/**
 * 拉取全部连接的在线状态。
 * force=true 跳过服务端 45s 缓存，重新探测一遍（用于「刷新状态」）。
 */
export async function listConnectionHealth(force = false): Promise<ConnHealth[]> {
  const { data } = await http.get<ConnHealth[]>("/connections/health", {
    params: force ? { force: 1 } : undefined,
    // 服务端并发探测最多约 12s（15 条 / 并发 6 / 单条 4s），前端放宽超时
    timeout: 20000,
  });
  return data;
}
