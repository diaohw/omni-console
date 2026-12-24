import type { AxiosInstance, InternalAxiosRequestConfig } from "axios";
import { askSafetyConfirm } from "../lib/safetyConfirm";
import { useConnectionStore } from "../stores/connectionStore";

/**
 * 写入安全网关的前端配合层：
 *  - 请求拦截：自动为对应连接附带临时解锁令牌 X-Omni-Unlock
 *  - 响应拦截：
 *      403 READONLY_CONN      → 询问用户是否临时解锁 60s 后重放请求
 *      428 CONFIRM_REQUIRED   → 展示目标连接/动作/风险/请求内容，用户确认后兑换一次性令牌并重放
 *
 * 这是服务端强制的二次确认的交互层，不能绕过：不确认就拿不到 X-Omni-Confirm。
 */

export const HEADER_UNLOCK = "X-Omni-Unlock";
export const HEADER_CONFIRM = "X-Omni-Confirm";

export interface UnlockInfo {
  token: string;
  expiresAt: number; // unix 秒
  ttl: number;
}

const unlocks = new Map<string, UnlockInfo>();
const listeners = new Set<() => void>();
let boundClient: AxiosInstance | null = null;

function notify() {
  listeners.forEach((cb) => {
    try {
      cb();
    } catch {
      /* ignore */
    }
  });
}

export function subscribeUnlock(cb: () => void): () => void {
  listeners.add(cb);
  return () => listeners.delete(cb);
}

export function getUnlockInfo(connId: string | undefined): UnlockInfo | null {
  if (!connId) return null;
  const info = unlocks.get(connId);
  if (!info) return null;
  if (info.expiresAt * 1000 <= Date.now()) {
    unlocks.delete(connId);
    return null;
  }
  return info;
}

export function getUnlockToken(connId: string | undefined): string | undefined {
  return getUnlockInfo(connId)?.token;
}

/** 当前所有仍在有效期内的临时解锁（用于全局状态栏显示/一键锁定）。 */
export function listActiveUnlocks(): Array<{ connId: string; expiresAt: number }> {
  const now = Date.now();
  const out: Array<{ connId: string; expiresAt: number }> = [];
  for (const [connId, info] of unlocks) {
    if (info.expiresAt * 1000 <= now) {
      unlocks.delete(connId);
      continue;
    }
    out.push({ connId, expiresAt: info.expiresAt });
  }
  return out;
}

/**
 * 从接口 URL 提取连接 ID。
 *
 * 要同时兼容两种形态，否则二次确认会失效：
 *  - 网关绝对路径：http://127.0.0.1:18000/api/database/{id}/...
 *  - axios 实例内的相对路径：/database/{id}/...（baseURL 单独配置，config.url 里没有 /api）
 */
export function extractConnId(url?: string): string | undefined {
  if (!url) return undefined;
  const types = "(?:database|redis|mongo|es|influxdb|kafka|rabbitmq|rocketmq|mqtt|zk|ssh)";
  const m =
    new RegExp(`(?:^|/)api/${types}/([^/?#]+)`).exec(url) ??
    new RegExp(`^/${types}/([^/?#]+)`).exec(url);
  return m ? decodeURIComponent(m[1]) : undefined;
}

export async function unlockConnection(connId: string, ttlSeconds: 60 | 300 = 60): Promise<UnlockInfo> {
  if (!boundClient) throw new Error("HTTP 客户端尚未初始化");
  const { data } = await boundClient.post<UnlockInfo>(`/database/${connId}/safety/unlock`, {
    ttlSeconds,
  });
  unlocks.set(connId, data);
  notify();
  return data;
}

export async function lockConnection(connId: string): Promise<void> {
  if (!boundClient) throw new Error("HTTP 客户端尚未初始化");
  const token = getUnlockToken(connId) ?? "";
  await boundClient.post(`/database/${connId}/safety/lock`, { token });
  unlocks.delete(connId);
  notify();
}

function parseRequestJson(config: InternalAxiosRequestConfig): any {
  if (config.data && typeof config.data === "object") return config.data;
  const raw = typeof config.data === "string" ? config.data : "";
  if (!raw) return null;
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}

/**
 * 确认/解锁应绑定实际写入目标连接：结构同步与数据对比的 apply 接口路径里是当前工作台连接，
 * 实际写入目标连接在请求体 target.connId 中（跨连接对比时两者不同）。
 */
function effectiveConnId(config: InternalAxiosRequestConfig, pathConnId: string): string {
  const url = config.url ?? "";
  if (/\/(schema-compare|data-compare)\/apply(?:\?|$)/.test(url)) {
    const targetId = parseRequestJson(config)?.target?.connId;
    if (typeof targetId === "string" && targetId.trim()) return targetId.trim();
  }
  return pathConnId;
}

function describeConfig(config: InternalAxiosRequestConfig): string {
  const raw = typeof config.data === "string" ? config.data : "";
  if (!raw) return "";
  try {
    const obj = JSON.parse(raw);
    if (typeof obj?.sql === "string") return obj.sql.slice(0, 600);
    if (Array.isArray(obj?.statements)) return `DDL statements: ${obj.statements.length}`;
    // 表级接口（维护 / 清空 / 截断 / 重命名等）参数是 {schema, table, op}
    if (typeof obj?.table === "string") {
      const target = obj.schema ? `${obj.schema}.${obj.table}` : obj.table;
      return obj.op ? `目标表：${target}\n操作：${obj.op}` : `目标表：${target}`;
    }
  } catch {
    /* keep raw */
  }
  return raw.slice(0, 600);
}

/** 连接名：确认框里显示名字比一串哈希 ID 好认，取不到时退回 ID。 */
function connNameOf(connId: string): string | undefined {
  try {
    return useConnectionStore.getState().connections.find((c) => c.id === connId)?.name;
  } catch {
    return undefined;
  }
}

export function setupSafetyInterceptor(http: AxiosInstance) {
  boundClient = http;

  http.interceptors.request.use((config) => {
    const pathConnId = extractConnId(config.url);
    const connId = pathConnId ? effectiveConnId(config, pathConnId) : undefined;
    const info = getUnlockInfo(connId);
    if (connId && info) {
      config.headers = config.headers ?? {};
      (config.headers as Record<string, string>)[HEADER_UNLOCK] = info.token;
    }
    return config;
  });

  http.interceptors.response.use(
    (res) => res,
    async (error) => {
      const config = error?.config as
        | (InternalAxiosRequestConfig & { _omniSafetyRetried?: boolean })
        | undefined;
      const status = error?.response?.status;
      const data = error?.response?.data;
      if (!config || config._omniSafetyRetried || !data || typeof data !== "object") {
        return Promise.reject(error);
      }
      const pathConnId = extractConnId(config.url);
      if (!pathConnId) return Promise.reject(error);
      const connId = effectiveConnId(config, pathConnId);

      if (status === 403 && data.code === "READONLY_CONN") {
        const ok = await askSafetyConfirm({
          kind: "unlock",
          title: "只读连接需要临时解锁",
          connId,
          connName: connNameOf(connId),
          detail: describeConfig(config),
          danger: false,
          okText: "解锁 60 秒并执行",
          note: "解锁仅对当前连接生效，60 秒后自动恢复，可在工具栏手动重新锁定。",
        });
        if (!ok) {
          error.response.data = {
            ...data,
            error: "写操作已取消：连接处于只读模式（未临时解锁）",
          };
          return Promise.reject(error);
        }
        try {
          const info = await unlockConnection(connId, 60);
          config._omniSafetyRetried = true;
          config.headers = config.headers ?? {};
          (config.headers as Record<string, string>)[HEADER_UNLOCK] = info.token;
          return http.request(config);
        } catch (e) {
          return Promise.reject(e);
        }
      }

      if (status === 428 && data.code === "CONFIRM_REQUIRED" && data.challengeId) {
        // 业务层（表右键的删除/清空/截断等）已经用同一个确认框问过了，
        // 这里不再弹第二道，只把服务端要求的一次性令牌兑换掉。
        const preConfirmed = config.omniPreConfirmed === true;
        const ok = preConfirmed
          ? true
          : await askSafetyConfirm({
              kind: "confirm",
              title: data.production ? "生产环境写操作确认" : "确认执行写操作",
              action: typeof data.action === "string" ? data.action : undefined,
              risk: typeof data.risk === "string" ? data.risk : undefined,
              reason: typeof data.reason === "string" ? data.reason : undefined,
              production: !!data.production,
              connId,
              connName: connNameOf(connId),
              detail: describeConfig(config),
              danger: !!data.production || data.risk === "high",
              okText: "确认执行",
              note: "本次确认仅对这一次操作有效，确认后立即执行。",
            });
        if (!ok) {
          error.response.data = { ...data, error: "已取消写操作（未通过二次确认）" };
          return Promise.reject(error);
        }
        try {
          const resp = await http.post<{ token: string }>(
            `/database/${connId}/safety/confirm`,
            { challengeId: data.challengeId },
            { skipEngineFailure: true }
          );
          config._omniSafetyRetried = true;
          config.headers = config.headers ?? {};
          (config.headers as Record<string, string>)[HEADER_CONFIRM] = resp.data.token;
          return http.request(config);
        } catch (e: any) {
          if (e?.response?.data) {
            e.response.data = {
              ...e.response.data,
              error: e.response.data.error ?? "二次确认失败，请重试",
            };
          }
          return Promise.reject(e);
        }
      }

      return Promise.reject(error);
    }
  );
}