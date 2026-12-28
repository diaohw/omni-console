import { http } from "./client";

/** 单表迁移结果。 */
export interface CopyTableStat {
  table: string;
  rows: number;
  copied: number;
  skipped: boolean;
}

/** 切换存储时的数据迁移结果。 */
export interface CopyReport {
  mode: "overwrite" | "skip";
  tables: CopyTableStat[];
  total: number;
  at: string;
}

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
  /** 切换存储时的数据迁移策略；留空时目标库为空则自动迁移，非空则返回 409 让用户选择 */
  migrateMode?: "overwrite" | "skip";
  /** 本次实际执行的迁移结果 */
  migrated?: CopyReport;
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

/** 运行期策略：缓存连接的空闲回收与单条 SQL 的执行上限。 */
export interface RuntimeSettings {
  /** 超过该分钟数未使用的缓存连接会被后端关闭；0 表示不回收 */
  idleTimeoutMinutes: number;
  defaultIdleTimeoutMinutes: number;
  idleTimeoutSeconds: number;
  /** 单条 SQL 最长执行秒数，到点由后端取消语句并释放连接；0 表示不限 */
  statementTimeoutSeconds: number;
  defaultStatementTimeoutSeconds: number;
  /** 当前登记在回收表里的连接数（诊断用） */
  cachedConnections: number;
  configPath: string;
}

export async function getRuntimeSettings(): Promise<RuntimeSettings> {
  const { data } = await http.get<RuntimeSettings>("/settings/runtime");
  return data;
}

export async function saveRuntimeSettings(
  payload: Pick<RuntimeSettings, "idleTimeoutMinutes" | "statementTimeoutSeconds">
): Promise<RuntimeSettings> {
  const { data } = await http.put<RuntimeSettings>("/settings/runtime", payload);
  return data;
}
