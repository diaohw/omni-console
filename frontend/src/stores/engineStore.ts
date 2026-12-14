import { create } from "zustand";

/**
 * 引擎可用性：给「整个后端都不可用」一个全局状态，别让每个面板各自弹 500。
 *
 * 判定原则：
 * - 网络层失败（没有 response）或 5xx → 记一次失败
 * - 任意请求成功 → 立即恢复
 * - 连续 DOWN_AFTER 次失败才升级成「引擎不可用」，避免单个接口的偶发 5xx 就遮住整个界面
 */
export type EngineStatus = "ok" | "down";

const DOWN_AFTER = 2;

interface EngineState {
  status: EngineStatus;
  /** 最近一次失败原因，直接给用户看（HTTP 状态 / 网络错误码） */
  reason: string;
  /** 最近一次成功请求的时间戳，用来提示「数据显示的是几点前的」 */
  lastOkAt: number;
  /** 连续失败次数 */
  strikes: number;
  /** 用户点了「先按缓存看」：恢复之前不再遮挡界面 */
  dismissed: boolean;
  markOk: () => void;
  markFail: (reason: string) => void;
  dismiss: () => void;
}

export const useEngineStore = create<EngineState>((set, get) => ({
  status: "ok",
  reason: "",
  lastOkAt: Date.now(),
  strikes: 0,
  dismissed: false,

  markOk: () => {
    const s = get();
    // 请求很密，别每次成功都写 state：5 秒内只更新一次时间戳
    if (s.status === "ok" && s.strikes === 0 && Date.now() - s.lastOkAt < 5000) return;
    set({ status: "ok", strikes: 0, reason: "", lastOkAt: Date.now(), dismissed: false });
  },

  markFail: (reason) => {
    const s = get();
    const strikes = s.strikes + 1;
    if (s.status === "ok" && strikes < DOWN_AFTER) {
      set({ strikes, reason });
      return;
    }
    set({ status: "down", strikes, reason });
  },

  dismiss: () => set({ dismissed: true }),
}));
