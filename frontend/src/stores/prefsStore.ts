import { create } from "zustand";
import {
  clearPreferences,
  getPreferences,
  savePreferences,
} from "../api/preferences";

/**
 * 用户偏好的唯一真源：服务端 user_pref 表。
 *
 * 读写策略：
 *   - 启动：先用 localStorage 里的旧值渲染（避免白屏/闪主题），再拉服务端覆盖；
 *   - 服务端为空、本地有值时，把本地值一次性推上去（老用户平滑迁移）；
 *   - 写入：合并 300ms 内的多次改动后批量 PUT，拖拽滑块这类高频操作不会打爆接口；
 *   - 只存偏好，不存「当前库 / 打开的标签 / 面板宽度」这类本机会话状态。
 */
export interface PrefsState {
  values: Record<string, string>;
  ready: boolean;
}

export const usePrefsStore = create<PrefsState>(() => ({
  values: {},
  ready: false,
}));

/** 偏好键：集中在这里，避免各处字符串拼错。 */
export const PREF_KEYS = {
  themeMode: "theme.mode",
  pageSize: "grid.pageSize",
  nullDisplay: "grid.nullDisplay",
  copyInsertLimit: "grid.copyInsertLimit",
  connectionsView: "connections.view",
  sidebarCollapsed: "ui.sidebarCollapsed",
  esCondCollapsed: "es.condCollapsed",
  mongoCondCollapsed: "mongo.condCollapsed",
} as const;

export type PrefKey = (typeof PREF_KEYS)[keyof typeof PREF_KEYS];

let pending: Record<string, string> = {};
let timer: ReturnType<typeof setTimeout> | null = null;
let hydrating = false;

/** 同步读取偏好：服务端值 > 本地镜像 > 兜底值。 */
export function prefGet(key: string, fallback = ""): string {
  const v = usePrefsStore.getState().values[key];
  if (v !== undefined) return v;
  try {
    return localStorage.getItem(key) ?? fallback;
  } catch {
    return fallback;
  }
}

function flush() {
  timer = null;
  const payload = pending;
  pending = {};
  if (Object.keys(payload).length === 0) return;
  void savePreferences(payload).catch(() => {
    // 写失败不阻塞界面：本地镜像仍在，下次改动会再带上去
  });
}

/** 写偏好：立即生效（内存 + 本地镜像），服务端 300ms 内合并提交。 */
export function setPref(key: string, value: string | number) {
  const v = String(value);
  const { values } = usePrefsStore.getState();
  if (values[key] === v) return;
  usePrefsStore.setState({ values: { ...values, [key]: v } });
  try {
    localStorage.setItem(key, v);
  } catch {
    // 存储被禁用时只保留内存态
  }
  if (hydrating) return; // 迁移阶段不往回写
  pending[key] = v;
  if (timer) clearTimeout(timer);
  timer = setTimeout(flush, 300);
}

/** 从本地旧位置收集已有偏好（兼容升级前的 localStorage / zustand 持久化）。 */
function readLegacy(): Record<string, string> {
  const out: Record<string, string> = {};
  const put = (key: string, raw: string | null | undefined, pick?: (v: string) => string) => {
    if (raw === null || raw === undefined || raw === "") return;
    out[key] = pick ? pick(raw) : raw;
  };
  try {
    put(PREF_KEYS.connectionsView, localStorage.getItem("omni.connView"));
    put(PREF_KEYS.sidebarCollapsed, localStorage.getItem("omni.sidebarCollapsed"));
    put(PREF_KEYS.esCondCollapsed, localStorage.getItem("omni.es.condCollapsed"));
    const settings = localStorage.getItem("omni-console.settings");
    if (settings) {
      const s = JSON.parse(settings)?.state ?? {};
      if (s.pageSize) out[PREF_KEYS.pageSize] = String(s.pageSize);
      if (s.nullDisplay) out[PREF_KEYS.nullDisplay] = String(s.nullDisplay);
      if (s.copyInsertLimit) out[PREF_KEYS.copyInsertLimit] = String(s.copyInsertLimit);
    }
    const theme = localStorage.getItem("omni-console.theme");
    if (theme) {
      const t = JSON.parse(theme)?.state ?? {};
      if (t.mode) out[PREF_KEYS.themeMode] = String(t.mode);
    }
  } catch {
    // 本地数据坏了就当没有，服务端会补回来
  }
  return out;
}

/**
 * 启动时同步偏好。返回服务端整包（已含迁移结果）。
 * 失败时保持本地值可用，界面不因此报错。
 */
export async function hydratePrefs(): Promise<Record<string, string>> {
  try {
    const res = await getPreferences();
    let values = res.values ?? {};
    if (Object.keys(values).length === 0) {
      const legacy = readLegacy();
      if (Object.keys(legacy).length > 0) {
        hydrating = true;
        values = legacy;
        await savePreferences(legacy).catch(() => undefined);
        hydrating = false;
      }
    }
    usePrefsStore.setState({ values, ready: true });
    // 把服务端值同步回本地镜像，下次首屏直接用最新值
    for (const [k, v] of Object.entries(values)) {
      try {
        localStorage.setItem(k, v);
      } catch {
        // ignore
      }
    }
    return values;
  } catch {
    usePrefsStore.setState({ values: readLegacy(), ready: true });
    return usePrefsStore.getState().values;
  }
}

/** 监听偏好变化（供非 React 场景使用）。 */
export function onPrefChange(key: string, cb: (value: string) => void): () => void {
  let prev = usePrefsStore.getState().values[key];
  return usePrefsStore.subscribe((s) => {
    const next = s.values[key];
    if (next !== undefined && next !== prev) {
      prev = next;
      cb(next);
    }
  });
}

/** 重置当前账号的全部偏好（界面「恢复默认」用）。 */
export async function resetPrefs() {
  await clearPreferences();
  usePrefsStore.setState({ values: {} });
}

/**
 * 清掉本机的偏好镜像（登出时调用）。
 *
 * 服务端偏好按账号保存，不受影响；但共用一台机器时，
 * 下一个账号登录前不能还留着上一个人的主题 / 每页行数。
 */
export function clearLocalPrefs() {
  usePrefsStore.setState({ values: {}, ready: false });
  const keys = new Set<string>([
    ...Object.values(PREF_KEYS),
    // 升级前的旧位置，一并清掉，避免下次启动又把上一个人的值迁移上去
    "omni.connView",
    "omni.sidebarCollapsed",
    "omni.es.condCollapsed",
    "omni-console.settings",
    "omni-console.theme",
    "omni-console.connections",
    "omni-console.sidebarGroups",
  ]);
  for (const k of keys) {
    try {
      localStorage.removeItem(k);
    } catch {
      // ignore
    }
  }
}
