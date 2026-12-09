import { create } from "zustand";
import { persist } from "zustand/middleware";

/** NULL 值的显示方式 */
export type NullDisplay = "NULL" | "(null)" | "空";

export interface SettingsState {
  /** 数据网格每页行数 */
  pageSize: number;
  /** NULL 显示方式 */
  nullDisplay: NullDisplay;
  /** 复制为 INSERT 的最大行数 */
  copyInsertLimit: number;

  setPageSize: (n: number) => void;
  setNullDisplay: (v: NullDisplay) => void;
  setCopyInsertLimit: (n: number) => void;
}

export const PAGE_SIZE_OPTIONS = [20, 50, 100, 200, 500];
export const NULL_DISPLAY_OPTIONS: NullDisplay[] = ["NULL", "(null)", "空"];
export const INSERT_LIMIT_OPTIONS = [50, 100, 200, 500, 1000];

export const useSettingsStore = create<SettingsState>()(
  persist(
    (set) => ({
      pageSize: 50,
      nullDisplay: "NULL",
      copyInsertLimit: 100,

      setPageSize: (pageSize) => set({ pageSize }),
      setNullDisplay: (nullDisplay) => set({ nullDisplay }),
      setCopyInsertLimit: (copyInsertLimit) => set({ copyInsertLimit }),
    }),
    { name: "omni-console.settings" }
  )
);

/** 按设置格式化 NULL 显示（供数据网格等使用）。 */
export function nullText(v: NullDisplay): string {
  return v;
}
