import { create } from "zustand";
import { persist } from "zustand/middleware";
import { FOLLOW_DARK, FOLLOW_LIGHT, getPalette } from "../theme/palettes";
import type { ThemeChoice, ThemeId } from "../theme/palettes";

interface ThemeState {
  /** 用户选择的主题；system 表示跟随操作系统在经典浅色/经典深色间自动切 */
  mode: ThemeChoice;
  /** 实际生效的主题 id（mode 为 system 时按系统推导） */
  active: ThemeId;
  /** 实际生效的深色状态，编辑器主题、图表等只认这一个布尔 */
  dark: boolean;

  setMode: (mode: ThemeChoice) => void;
  /** 在 light / dark 两套基准主题之间切换（会把 mode 固定下来） */
  toggle: () => void;
  setDark: (dark: boolean) => void;
}

const systemDark = () =>
  typeof window !== "undefined" &&
  window.matchMedia("(prefers-color-scheme: dark)").matches;

/**
 * 换肤瞬间禁用过渡（见 index.css 的 html[data-theme-switching]）。
 * 颜色全部来自 CSS 变量，若放任各元素的 transition-colors 生效，
 * 大块区域会各自插值，出现半新半旧的中间帧；直接跳变更像控制台该有的手感。
 */
let switchTimer = 0;
function markSwitching() {
  if (typeof document === "undefined") return;
  const el = document.documentElement;
  el.dataset.themeSwitching = "true";
  window.clearTimeout(switchTimer);
  switchTimer = window.setTimeout(() => {
    delete el.dataset.themeSwitching;
  }, 140);
}

function resolve(mode: ThemeChoice): { active: ThemeId; dark: boolean } {
  if (mode === "system") {
    return systemDark()
      ? { active: FOLLOW_DARK, dark: true }
      : { active: FOLLOW_LIGHT, dark: false };
  }
  const p = getPalette(mode);
  return { active: p.id, dark: p.dark };
}

export const useThemeStore = create<ThemeState>()(
  persist(
    (set, get) => ({
      mode: "system",
      ...resolve("system"),

      setMode: (mode) => {
        if (mode !== get().mode) markSwitching();
        set({ mode, ...resolve(mode) });
      },

      toggle: () => {
        const dark = !get().dark;
        const mode: ThemeChoice = dark ? FOLLOW_DARK : FOLLOW_LIGHT;
        set({ mode, ...resolve(mode) });
      },

      setDark: (dark) => {
        const mode: ThemeChoice = dark ? FOLLOW_DARK : FOLLOW_LIGHT;
        set({ mode, ...resolve(mode) });
      },
    }),
    {
      name: "omni-console.theme",
      // 只持久化选择本身，active/dark 由它推导，避免存下与系统状态不一致的陈旧值
      partialize: (s) => ({ mode: s.mode }),
      onRehydrateStorage: () => (state) => {
        if (!state) return;
        useThemeStore.setState(resolve(state.mode));
      },
    }
  )
);
