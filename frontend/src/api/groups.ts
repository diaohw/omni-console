import { http } from "./client";
import type { GroupInfo } from "../types";

export async function listGroups(): Promise<GroupInfo[]> {
  const { data } = await http.get<GroupInfo[]>("/groups");
  return data;
}

export async function createGroup(name: string, parentId = ""): Promise<GroupInfo> {
  const { data } = await http.post<GroupInfo>("/groups", { name, parentId });
  return data;
}

export async function updateGroup(id: string, name: string): Promise<GroupInfo> {
  const { data } = await http.put<GroupInfo>(`/groups/${id}`, { name });
  return data;
}

export async function deleteGroup(id: string): Promise<void> {
  await http.delete(`/groups/${id}`);
}

/** 保存同级分组的先后顺序（拖拽排序）：ids 为该层级分组的完整顺序 */
export async function reorderGroups(parentId: string, ids: string[]): Promise<void> {
  await http.put("/groups/order", { parentId, ids });
}
