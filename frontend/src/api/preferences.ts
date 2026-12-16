import { http } from "./client";

/** 偏好整包：key → 值（值都是字符串，复杂结构自行 JSON 编码）。 */
export interface PrefsPayload {
  userId: string;
  values: Record<string, string>;
}

/** 拉取当前账号的偏好。 */
export async function getPreferences(): Promise<PrefsPayload> {
  const { data } = await http.get<PrefsPayload>("/preferences");
  return data;
}

/** 批量写入偏好；value 传空串表示删除该键。 */
export async function savePreferences(
  values: Record<string, string>
): Promise<PrefsPayload> {
  const { data } = await http.put<PrefsPayload>("/preferences", { values });
  return data;
}

/** 清空当前账号的偏好（重置界面用）。 */
export async function clearPreferences(): Promise<PrefsPayload> {
  const { data } = await http.delete<PrefsPayload>("/preferences");
  return data;
}
