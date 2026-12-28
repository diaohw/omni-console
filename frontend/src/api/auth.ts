import { http } from "./client";

export interface AuthUser {
  id: string;
  username: string;
  role: string;
  /** 初始账户（内置管理员）：不可删除、不可降级 */
  isOwner?: boolean;
  createdAt: number;
}

export interface AuditEntry {
  time: number;
  user: string;
  action: string;
  detail: string;
}

export interface LoginResult {
  token: string;
  username: string;
  role: string;
}

export async function login(username: string, password: string): Promise<LoginResult> {
  const { data } = await http.post<LoginResult>(`/auth/login`, { username, password });
  return data;
}

/** 退出登录：服务端吊销 token，本地由调用方清理。 */
export async function logout(): Promise<void> {
  await http.post(`/auth/logout`).catch(() => undefined);
}

/** 当前登录账号；单机未启用鉴权时后端返回本机管理员。 */
export async function me(): Promise<AuthUser> {
  const { data } = await http.get<AuthUser>(`/auth/me`);
  return data;
}

/** 这个实例是否强制登录（cluster 模式为 true）。 */
export async function getAuthMode(): Promise<boolean> {
  const { data } = await http.get<{ authRequired: boolean }>(`/auth/mode`);
  return !!data.authRequired;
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

/** 调整角色（admin / user）。 */
export async function updateUserRole(username: string, role: string): Promise<void> {
  await http.put(`/auth/users/${encodeURIComponent(username)}`, { role });
}

/** 管理员重置他人密码。 */
export async function resetPassword(username: string, password: string): Promise<void> {
  await http.post(`/auth/users/${encodeURIComponent(username)}/password`, { password });
}

/** 修改自己的密码（需校验旧密码）。 */
export async function changePassword(oldPassword: string, newPassword: string): Promise<void> {
  await http.post(`/auth/password`, { oldPassword, newPassword });
}

export async function deleteUser(username: string): Promise<void> {
  await http.delete(`/auth/users/${encodeURIComponent(username)}`);
}

export async function listAudits(): Promise<AuditEntry[]> {
  const { data } = await http.get<AuditEntry[]>(`/auth/audits`);
  return data;
}
