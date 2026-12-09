import { http } from "./client";

export interface ZkNode {
  path: string;
  data: string;
  version: number;
  ctime: number;
  ephemeral: boolean;
}

export async function listChildren(id: string, path: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/zk/${id}/children`, {
    params: { path },
  });
  return data;
}

export async function getNode(id: string, path: string): Promise<ZkNode> {
  const { data } = await http.get<ZkNode>(`/zk/${id}/node`, {
    params: { path },
  });
  return data;
}

export async function createNode(id: string, path: string, data: string): Promise<void> {
  await http.post(`/zk/${id}/create`, { path, data });
}

export async function setNodeData(id: string, path: string, data: string): Promise<void> {
  await http.post(`/zk/${id}/set`, { path, data });
}

export async function deleteNode(id: string, path: string): Promise<void> {
  await http.post(`/zk/${id}/delete`, { path });
}
