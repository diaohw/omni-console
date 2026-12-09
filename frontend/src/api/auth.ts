import { http } from "./client";

export interface AuthUser {
  id: string;
  username: string;
  role: string;
  createdAt: number;
}

export interface AuditEntry {
  time: number;
  user: string;
  action: string;
  detail: string;
}

export async function login(username: string, password: string): Promise<string> {
  const { data } = await http.post<{ token: string }>(`/auth/login`, {
    username,
    password,
  });
  return data.token;
}

export async function listUsers(): Promise<AuthUser[]> {
  const { data } = await http.get<AuthUser[]>(`/auth/users`);
  return data;
}

export async function createUser(
  username: string,
  password: string,
  role: string
): Promise<void> {
  await http.post(`/auth/users`, { username, password, role });
}

export async function deleteUser(username: string): Promise<void> {
  await http.delete(`/auth/users/${username}`);
}

export async function listAudits(): Promise<AuditEntry[]> {
  const { data } = await http.get<AuditEntry[]>(`/auth/audits`);
  return data;
}
