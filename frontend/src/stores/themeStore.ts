import { create } from "zustand";
import { persist } from "zustand/middleware";

export type ThemeMode = "light" | "dark" | "system";

interface ThemeState {
  /** 用户选择的主题模式 */
  mode: ThemeMode;
  /** 实际生效的深色状态（system 时跟随系统） */
  dark: boolean;

  setMode: (mode: ThemeMode) => void;
  /** 在亮/暗之间切换（会把 mode 固定为 light 或 dark） */
  toggle: () => void;
  setDark: (dark: boolean) => void;
}

const systemDark = () =>
  typeof window !== "undefined" &&
  window.matchMedia("(prefers-color-scheme: dark)").matches;

export const useThemeStore = create<ThemeState>()(
  persist(
    (set, get) => ({
      mode: "system",
      dark: systemDark(),

      setMode: (mode) =>
        set({
          mode,
          dark: mode === "system" ? systemDark() : mode === "dark",
        }),

      toggle: () => {
        const dark = !get().dark;
        set({ dark, mode: dark ? "dark" : "light" });
      },

      setDark: (dark) => set({ dark, mode: dark ? "dark" : "light" }),
    }),
    {
      name: "omni-console.theme",
      partialize: (s) => ({ mode: s.mode, dark: s.dark }),
    }
  )
);
