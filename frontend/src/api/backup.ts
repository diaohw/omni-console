import { http } from "./client";
import { HEADER_CONFIRM, HEADER_UNLOCK, unlockConnection } from "./safety";

export interface BackupPlan {
  id: string;
  name: string;
  connId: string;
  connName: string;
  database: string;
  schema: string;
  include: string[];
  exclude: string[];
  format: "sql" | "sql.gz" | string;
  structure: boolean;
  data: boolean;
  dropTable: boolean;
  maxRows: number;
  frequency: "hourly" | "daily" | "weekly" | string;
  hour: number;
  minute: number;
  weekday: number;
  keep: number;
  outputDir: string;
  enabled: boolean;
  nextRunAt: number;
  defaultDir: string;
  createdAt: string;
  updatedAt: string;
}

export type BackupPlanPayload = Omit<BackupPlan, "id" | "connName" | "nextRunAt" | "defaultDir" | "createdAt" | "updatedAt">;

export interface BackupHistory {
  id: string;
  planId: string;
  connId: string;
  connName: string;
  triggerType: string;
  status: "running" | "success" | "failed" | "cancelled" | string;
  filePath: string;
  fileName: string;
  format: string;
  fileSize: number;
  tablesJson: string;
  error: string;
  startedAt: number;
  finishedAt: number;
  elapsedMs: number;
  createdAt: string;
}

export interface RestoreBackupResult {
  connId: string;
  database: string;
  schema: string;
  statements: number;
  applied: number;
  skipped: number;
  failed: number;
  rows: number;
  tables: string[];
  errors: string[];
  elapsedMs: number;
}

export async function listBackupPlans(connId?: string): Promise<BackupPlan[]> {
  const { data } = await http.get<BackupPlan[]>("/backups/plans", {
    params: connId ? { connId } : undefined,
  });
  return data ?? [];
}

export async function saveBackupPlan(plan: BackupPlanPayload, id?: string): Promise<BackupPlan> {
  const { data } = await http.request<BackupPlan>({
    url: id ? `/backups/plans/${id}` : "/backups/plans",
    method: id ? "PUT" : "POST",
    data: plan,
  });
  return data;
}

export async function deleteBackupPlan(id: string): Promise<void> {
  await http.delete(`/backups/plans/${id}`);
}

export async function runBackupPlan(id: string): Promise<BackupHistory> {
  const { data } = await http.post<BackupHistory>(`/backups/plans/${id}/run`);
  return data;
}

export async function listBackupHistory(params?: {
  connId?: string;
  planId?: string;
}): Promise<BackupHistory[]> {
  const { data } = await http.get<BackupHistory[]>("/backups/history", { params });
  return data ?? [];
}

export async function cancelBackupHistory(id: string): Promise<void> {
  await http.post(`/backups/history/${id}/cancel`);
}

export async function deleteBackupHistory(id: string): Promise<void> {
  await http.delete(`/backups/history/${id}`);
}

/** 下载备份文件并触发浏览器保存（走 blob，保留后端 Content-Disposition 文件名）。 */
export async function downloadBackupHistory(id: string): Promise<string> {
  const res = await http.get<Blob>(`/backups/history/${id}/download`, {
    responseType: "blob",
    timeout: 300_000,
  });
  const cd = String(res.headers["content-disposition"] ?? "");
  const star = /filename\*=UTF-8''([^;]+)/i.exec(cd);
  const plain = /filename="?([^";]+)"?/i.exec(cd);
  const filename = star
    ? decodeURIComponent(star[1])
    : plain
      ? decodeURIComponent(plain[1])
      : `backup-${id}.sql`;
  const url = URL.createObjectURL(res.data);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1500);
  return filename;
}

export interface RestoreRequest {
  connId: string;
  database?: string;
  schema?: string;
  /** 逗号/换行分隔的表名，留空恢复全部对象 */
  tables?: string;
  stopOnError?: boolean;
  /** 从已有备份历史恢复时传 historyId */
  historyId?: string;
  /** 或者上传备份文件 */
  file?: File;
}

function buildRestoreForm(req: RestoreRequest): FormData {
  const fd = new FormData();
  fd.append("connId", req.connId);
  if (req.database) fd.append("database", req.database);
  if (req.schema) fd.append("schema", req.schema);
  if (req.tables) fd.append("tables", req.tables);
  fd.append("stopOnError", req.stopOnError ? "true" : "false");
  if (req.historyId) fd.append("historyId", req.historyId);
  if (req.file) fd.append("file", req.file, req.file.name);
  return fd;
}

/**
 * 从备份历史/上传文件恢复。
 *
 * 注意：/api/backups/restore 不在 /api/database/{id}/... 路径下，安全拦截器无法自动提取 connId，
 * 因此这里显式处理 403 READONLY_CONN（临时解锁）与 428 CONFIRM_REQUIRED（二次确认后重放）。
 */
export async function restoreBackup(req: RestoreRequest): Promise<RestoreBackupResult> {
  const headers: Record<string, string> = {};
  for (let attempt = 0; attempt < 4; attempt++) {
    try {
      const { data } = await http.post<RestoreBackupResult>("/backups/restore", buildRestoreForm(req), {
        headers,
        timeout: 600_000,
        skipEngineFailure: true,
      });
      return data;
    } catch (e: any) {
      const status = e?.response?.status;
      const data = e?.response?.data;
      if (status === 403 && data?.code === "READONLY_CONN" && !headers[HEADER_UNLOCK]) {
        const ok =
          typeof window !== "undefined" &&
          window.confirm(
            "当前连接处于只读模式，禁止执行恢复写入。\n\n是否临时解锁 60 秒以执行本次恢复？"
          );
        if (!ok) throw new Error("恢复已取消：连接处于只读模式");
        const info = await unlockConnection(req.connId, 60);
        headers[HEADER_UNLOCK] = info.token;
        continue;
      }
      if (status === 428 && data?.code === "CONFIRM_REQUIRED" && data?.challengeId && !headers[HEADER_CONFIRM]) {
        const lines = [
          data.production ? "【生产环境恢复确认】" : "【高危恢复操作确认】",
          data.error ? String(data.error) : "",
          `动作：${data.action ?? "backup_restore"}`,
          `风险级别：${data.risk ?? "high"}${data.reason ? `（${data.reason}）` : ""}`,
          `连接：${req.connId}`,
          req.database || req.schema ? `目标：${req.database || ""} / ${req.schema || ""}` : "",
          req.historyId ? `来源：备份历史 ${req.historyId}` : req.file ? `来源：上传文件 ${req.file.name}` : "",
          req.tables ? `仅恢复表：${req.tables}` : "将恢复备份中的全部表",
          "",
          "恢复可能覆盖目标库现有对象/数据，本次确认仅对这一次操作有效。是否继续？",
        ].filter(Boolean);
        const ok = typeof window !== "undefined" && window.confirm(lines.join("\n"));
        if (!ok) throw new Error("已取消恢复（未通过二次确认）");
        const resp = await http.post<{ token: string }>(
          `/database/${encodeURIComponent(req.connId)}/safety/confirm`,
          { challengeId: data.challengeId },
          { skipEngineFailure: true }
        );
        headers[HEADER_CONFIRM] = resp.data.token;
        continue;
      }
      throw e;
    }
  }
  throw new Error("恢复请求未完成：确认或解锁状态异常，请重试");
}