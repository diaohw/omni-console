import type { MessageInstance } from "antd/es/message/interface";

/**
 * 全局 toast 出口。
 * antd 的 message 需要拿到 App 上下文（主题、语言、holder），
 * 因此由 <ToastBridge/> 在应用根部注入实例；页面与组件统一调用 toastError，
 * 既保证提示可见，也保证控制台保留完整堆栈便于排查。
 */
let api: MessageInstance | null = null;
const recent = new Map<string, number>();

export function bindToast(instance: MessageInstance) {
  api = instance;
}

/** 只有状态码、没有服务端文案时，把状态码翻成人话，避免界面出现「HTTP 500」这类无信息量提示。 */
const STATUS_HINT: Record<number, string> = {
  400: "请求参数有误",
  401: "未授权或登录已过期",
  403: "没有访问权限",
  404: "请求的资源不存在或已删除",
  409: "资源冲突",
  413: "请求体过大",
  422: "参数校验未通过",
  429: "请求过于频繁",
  500: "引擎内部错误",
  501: "引擎不支持该操作",
  502: "网关异常，引擎可能已退出",
  503: "引擎未就绪或正在重启",
  504: "引擎响应超时",
};

/**
 * 驱动/存储层的原始错误（sql: no rows in result set、pq: …、dial tcp …）。
 * 这类文案对使用者没有意义，也不该把内部实现细节透到界面上；
 * 完整原文仍然打在控制台，便于排查。
 */
const INTERNAL_ERR_RE = /^(sql:|pq:|mysql:|pgx:|dm:|clickhouse:|dial tcp|.*\bno rows in result set\b)/i;

export function statusText(status: number): string {
  const hint = STATUS_HINT[status] ?? (status >= 500 ? "服务端错误" : "请求失败");
  return `${hint}（状态码 ${status}）`;
}

/** 从 axios/引擎错误里抽出可读文案：优先服务端 error 字段，其次网络层信息。 */
export function errText(e: unknown): string {
  const anyE = e as any;
  const data = anyE?.response?.data;
  if (typeof data === "string" && data.trim()) return data.trim();
  if (data?.error) {
    const msg = String(data.error);
    // 服务端把驱动原文当错误回过来时（例如 sql: no rows in result set），
    // 界面换成可读提示，原文交给控制台。
    if (INTERNAL_ERR_RE.test(msg)) {
      const status = anyE?.response?.status;
      return status ? statusText(status) : "服务端处理失败";
    }
    return msg;
  }
  if (data?.message) return String(data.message);
  if (anyE?.code === "ERR_NETWORK" || anyE?.message === "Network Error") {
    return "引擎未就绪或网络不可达";
  }
  if (anyE?.code === "ECONNABORTED") return "请求超时";
  if (anyE?.response?.status) return statusText(anyE.response.status);
  if (anyE?.message) return String(anyE.message);
  return "未知错误";
}

/**
 * 统一的错误提示：控制台留原文 + 界面弹一条可读提示。
 * 传 (前缀, error) 时拼成「前缀：原因」；只传 error 时直接展示原因。
 * - 网络层的原始报错通常很长（connectex: No connection could be made…），
 *   界面截断到 110 字，完整内容仍在控制台。
 * - 相同文案 2s 内只弹一次，避免 React 严格模式双挂载或批量请求失败时糊屏。
 */
export function toastError(textOrError: string | unknown, e?: unknown): void {
  let text: string;
  if (typeof textOrError === "string") {
    const detail = e === undefined ? "" : errText(e);
    text = detail ? `${textOrError}：${detail}` : textOrError;
    if (e !== undefined) console.error(textOrError, e);
  } else {
    text = errText(textOrError);
    console.error(textOrError);
  }

  const now = Date.now();
  if (recent.get(text) && now - (recent.get(text) as number) < 2000) return;
  recent.set(text, now);
  if (recent.size > 20) {
    for (const [k, at] of recent) if (now - at > 2000) recent.delete(k);
  }

  api?.error({
    content: text.length > 110 ? `${text.slice(0, 110)}…` : text,
    duration: 3.5,
  });
}