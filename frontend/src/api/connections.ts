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
