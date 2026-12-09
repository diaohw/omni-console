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
