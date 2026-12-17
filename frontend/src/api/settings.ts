import { http } from "./client";

export interface EngineSettings {
  driver: string;
  path: string;
  host: string;
  port: number;
  user: string;
  password: string; // 服务端返回 ***
  database: string;
  sslMode: string;
  dsn: string;

  // 只读
  currentDriver: string;
  currentTarget: string;
  configPath: string;
  restartRequired: boolean;
  /** 本次保存是否已在线切换（无需重启） */
  switched: boolean;
}

export async function getEngineSettings(): Promise<EngineSettings> {
  const { data } = await http.get<EngineSettings>("/settings/engine");
  return data;
}

export async function testEngineSettings(
  payload: Partial<EngineSettings>
): Promise<{ message: string }> {
  const { data } = await http.post<{ message: string }>("/settings/engine/test", payload);
  return data;
}

export async function saveEngineSettings(
  payload: Partial<EngineSettings>
): Promise<EngineSettings> {
  const { data } = await http.put<EngineSettings>("/settings/engine", payload);
  return data;
}

/** 运行期策略：缓存连接的空闲回收。 */
export interface RuntimeSettings {
  /** 超过该分钟数未使用的缓存连接会被后端关闭；0 表示不回收 */
  idleTimeoutMinutes: number;
  defaultIdleTimeoutMinutes: number;
  idleTimeoutSeconds: number;
  /** 当前登记在回收表里的连接数（诊断用） */
  cachedConnections: number;
  configPath: string;
}

export async function getRuntimeSettings(): Promise<RuntimeSettings> {
  const { data } = await http.get<RuntimeSettings>("/settings/runtime");
  return data;
}

export async function saveRuntimeSettings(
  payload: Pick<RuntimeSettings, "idleTimeoutMinutes">
): Promise<RuntimeSettings> {
  const { data } = await http.put<RuntimeSettings>("/settings/runtime", payload);
  return data;
}
