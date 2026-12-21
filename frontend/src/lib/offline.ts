import type { AxiosError } from "axios";

/** 从 axios/引擎错误里抽出原始文案：优先服务端 error 字段，其次 message / code。 */
function rawMessage(e: unknown): string {
  const anyE = e as AxiosError<{ error?: string; message?: string }> | null;
  const data = anyE?.response?.data;
  if (typeof data === "string") return data;
  if (data?.error) return String(data.error);
  if (data?.message) return String(data.message);
  if (anyE?.message) return String(anyE.message);
  if (anyE?.code) return String(anyE.code);
  return "";
}

// 端口未监听 / 拒绝连接 / 主机不通 / 连接被重置 / 网络层超时等不可达信号。
const OFFLINE_RE =
  /dial tcp|connectex|actively refused|connection refused|econnrefused|no connection could be made|connection reset|econnreset|reset by peer|no such host|unknown host|enotfound|ehostunreach|enetunreach|network is unreachable|no route to host|broken pipe|connection closed by|i\/o timeout|read tcp|dial error|err_network|network error/i;

/**
 * 判定一次请求失败是否属于「目标服务不可达」（端口未监听、拒绝连接、主机不通、超时等）。
 *
 * 注意：引擎本身连不上（无 response，浏览器层 Network Error）交给 EngineGate 全局遮罩，
 * 这里只识别「引擎在线、但它去连目标中间件被拒/超时」的情形，不计为某条连接离线。
 */
export function isOfflineError(e: unknown): boolean {
  if (!e) return false;
  const anyE = e as AxiosError;
  if (!anyE?.response) return false;
  return OFFLINE_RE.test(rawMessage(e));
}
