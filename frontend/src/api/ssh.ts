import { API_BASE, http } from "./client";

export interface FileInfo {
  name: string;
  isDir: boolean;
  size: number;
  mode: number;
  modTime: number;
}

export async function listFiles(id: string, path: string): Promise<FileInfo[]> {
  const { data } = await http.get<FileInfo[]>(`/ssh/${id}/files`, {
    params: { path },
  });
  return data;
}

export async function readFile(
  id: string,
  path: string,
): Promise<{ path: string; content: string }> {
  const { data } = await http.get<{ path: string; content: string }>(
    `/ssh/${id}/file`,
    { params: { path } },
  );
  return data;
}

export async function writeFile(
  id: string,
  path: string,
  content: string,
): Promise<void> {
  await http.post(`/ssh/${id}/file`, { path, content });
}

export async function deleteFile(id: string, path: string): Promise<void> {
  await http.delete(`/ssh/${id}/file`, { params: { path } });
}

export async function mkdir(id: string, path: string): Promise<void> {
  await http.post(`/ssh/${id}/mkdir`, { path });
}

export async function renameFile(
  id: string,
  oldPath: string,
  newPath: string,
): Promise<void> {
  await http.post(`/ssh/${id}/rename`, { oldPath, newPath });
}

export async function chmodFile(
  id: string,
  path: string,
  mode: number,
): Promise<void> {
  await http.post(`/ssh/${id}/chmod`, { path, mode });
}

export async function uploadFile(
  id: string,
  path: string,
  content: string,
): Promise<void> {
  await http.post(`/ssh/${id}/upload`, { path, content });
}

/**
 * 分块上传：body 直接是 Blob 字节流，不走 base64、不走 JSON。
 * 浏览器/WebView2 在 fetch 发送 Blob 时按二进制原样写出，8MB 分块不会把整文件读进内存。
 */

/** 远端已写字节数与 offset 对不上，调用方需要重新查大小再对齐。 */
export class OffsetMismatchError extends Error {}

function authHeaders(): Record<string, string> {
  const token = localStorage.getItem("omni.auth.token");
  return token ? { Authorization: `Bearer ${token}` } : {};
}

export async function uploadStat(
  id: string,
  path: string,
): Promise<{ exists: boolean; size: number }> {
  const res = await fetch(
    `${API_BASE}/ssh/${id}/upload/stat?path=${encodeURIComponent(path)}`,
    { headers: authHeaders() },
  );
  if (!res.ok) throw new Error(await res.text());
  return (await res.json()) as { exists: boolean; size: number };
}

export async function uploadChunk(
  id: string,
  path: string,
  blob: Blob,
  offset: number,
  total: number,
  signal?: AbortSignal,
): Promise<{ size: number; total: number }> {
  const res = await fetch(
    `${API_BASE}/ssh/${id}/upload/chunk?path=${encodeURIComponent(path)}&offset=${offset}&total=${total}`,
    {
      method: "PUT",
      headers: { ...authHeaders(), "Content-Type": "application/octet-stream" },
      body: blob,
      signal,
    },
  );
  if (res.status === 409) throw new OffsetMismatchError(await res.text());
  if (!res.ok) throw new Error(await res.text());
  return (await res.json()) as { size: number; total: number };
}

export async function finishUpload(
  id: string,
  tmpPath: string,
  dstPath: string,
): Promise<void> {
  await http.post(`/ssh/${id}/upload/finish`, { tmpPath, dstPath });
}

/** 桌面壳（Tauri）内运行：引擎 sidecar 在本机，可以让它直接写磁盘。 */
export const isDesktop = (): boolean =>
  typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;

/** Web 端下载直链：交给浏览器下载管理器，零内存占用。 */
export function downloadUrl(id: string, path: string): string {
  const token = localStorage.getItem("omni.auth.token");
  const q = `path=${encodeURIComponent(path)}${token ? `&token=${encodeURIComponent(token)}` : ""}`;
  return `${API_BASE}/ssh/${id}/download?${q}`;
}

/** 桌面端下载：由引擎把远端文件流式写到本机，dstPath 为空则落到用户下载目录。
 * 中断后再次调用会自动从 .part 续传，resumed 为续上的字节数。 */
export async function downloadTo(
  id: string,
  path: string,
  dstPath = "",
  resume = true,
): Promise<{ path: string; size: number; resumed: number }> {
  const { data } = await http.post<{
    path: string;
    size: number;
    resumed: number;
  }>(`/ssh/${id}/download/to`, { path, dstPath, resume });
  return data;
}

export function terminalWsUrl(connId: string): string {
  const isTauri =
    typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
  const base = isTauri
    ? "ws://127.0.0.1:18000"
    : `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}`;
  return `${base}/ws/terminal/${connId}`;
}

/** 运行状态：CPU / 内存 / 交换 / 网卡速率 / 磁盘挂载点 */
export interface SshStats {
  cpu: {
    /** -1 表示首次采样还没有对比基准 */
    percent: number;
    cores: number;
    load1: number;
    load5: number;
    load15: number;
  };
  mem: {
    total: number;
    used: number;
    available: number;
    percent: number;
    swapTotal: number;
    swapUsed: number;
    swapPercent: number;
  };
  nets: { name: string; rxRate: number; txRate: number }[];
  disks: {
    path: string;
    total: number;
    used: number;
    available: number;
    percent: number;
  }[];
  uptime: number;
  /** 采样时刻（毫秒） */
  at: number;
}

export interface SshProc {
  pid: number;
  cpu: number;
  mem: number;
  args: string;
}

export async function getSshStats(id: string): Promise<SshStats> {
  const { data } = await http.get<SshStats>(`/ssh/${id}/stats`);
  return data;
}

export async function listSshProcs(id: string): Promise<SshProc[]> {
  const { data } = await http.get<SshProc[]>(`/ssh/${id}/procs`);
  return data;
}

/** 系统信息浮层：操作系统 / 内核 / CPU 型号 / 内存交换明细 / 网卡累计流量 / 文件系统 */
export interface SshSysInfo {
  os: string;
  kernel: string;
  arch: string;
  host: string;
  ips: string[];
  load1: number;
  load5: number;
  load15: number;
  uptime: number;
  cpu: {
    name: string;
    cores: number;
    mhz: number;
    cache: string;
    bogomips: number;
  };
  usage: {
    user: number;
    system: number;
    nice: number;
    idle: number;
    iowait: number;
    irq: number;
    softirq: number;
    steal: number;
  };
  mem: {
    total: number;
    used: number;
    free: number;
    available: number;
    cached: number;
    buffers: number;
    percent: number;
  };
  swap: { total: number; used: number; free: number; percent: number };
  nets: { name: string; txBytes: number; rxBytes: number }[];
  disks: {
    device: string;
    path: string;
    total: number;
    used: number;
    available: number;
    percent: number;
  }[];
}

export async function getSshSysInfo(id: string): Promise<SshSysInfo> {
  const { data } = await http.get<SshSysInfo>(`/ssh/${id}/sysinfo`);
  return data;
}
