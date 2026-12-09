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
