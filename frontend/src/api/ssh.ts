import { http } from "./client";

export interface FileInfo {
  name: string;
  isDir: boolean;
  size: number;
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
  path: string
): Promise<{ path: string; content: string }> {
  const { data } = await http.get<{ path: string; content: string }>(
    `/ssh/${id}/file`,
    { params: { path } }
  );
  return data;
}

export async function writeFile(id: string, path: string, content: string): Promise<void> {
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
  newPath: string
): Promise<void> {
  await http.post(`/ssh/${id}/rename`, { oldPath, newPath });
}

export async function chmodFile(id: string, path: string, mode: number): Promise<void> {
  await http.post(`/ssh/${id}/chmod`, { path, mode });
}

export async function uploadFile(
  id: string,
  path: string,
  content: string
): Promise<void> {
  await http.post(`/ssh/${id}/upload`, { path, content });
}

export async function downloadFile(
  id: string,
  path: string
): Promise<{ path: string; content: string }> {
  const { data } = await http.get<{ path: string; content: string }>(
    `/ssh/${id}/download`,
    { params: { path } }
  );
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
