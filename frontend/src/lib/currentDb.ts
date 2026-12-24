/**
 * 「每个连接各自的当前库」。
 *
 * 早期版本把它存成一个全局 key（omni.currentDb），多连接共存时必然串台：
 * 在 Mongo/ClickHouse 里选过 omni_demo，切到 PostgreSQL 仍拿 omni_demo 去查，
 * 后端直接 500（库不存在）。这里改成按连接 ID 分开存。
 */

const PREFIX = "omni.currentDb";
const LEGACY_KEY = "omni.currentDb";

function keyOf(connId: string) {
  return `${PREFIX}.${connId}`;
}

/** 读某连接的当前库；没有就是空串，由调用方回退到连接的默认库或库列表首项 */
export function getConnDb(connId: string): string {
  if (!connId) return "";
  try {
    return localStorage.getItem(keyOf(connId)) ?? "";
  } catch {
    return "";
  }
}

/** 写某连接的当前库；传空串表示清掉 */
export function setConnDb(connId: string, db: string): void {
  if (!connId) return;
  try {
    if (db) localStorage.setItem(keyOf(connId), db);
    else localStorage.removeItem(keyOf(connId));
  } catch {
    /* localStorage 不可用时静默降级 */
  }
}

/**
 * 清掉旧版本的全局 key。
 * 旧值属于哪个连接已不可考，留着只会继续误伤别的连接，直接丢弃，
 * 用户下次进工作台按库列表自动选中即可。
 */
export function dropLegacyCurrentDb(): void {
  try {
    localStorage.removeItem(LEGACY_KEY);
  } catch {
    /* ignore */
  }
}
