import { create } from "zustand";
import { me } from "../api/auth";
import type { AuthUser } from "../api/auth";
import { clearLocalPrefs } from "./prefsStore";

interface AuthState {
  /** 当前登录账号；null 表示还没拉到 / 未启用鉴权且未登录 */
  user: AuthUser | null;
  loading: boolean;
  /** 拉取当前账号（有 token 或单机模式时都应能拿到） */
  refresh: () => Promise<AuthUser | null>;
  /** 登录成功后直接写入，省一次请求 */
  setUser: (u: AuthUser | null) => void;
  /** 清空本地登录态（token + 用户） */
  clear: () => void;
  isAdmin: () => boolean;
}

const TOKEN_KEY = "omni.auth.token";

export const useAuthStore = create<AuthState>((set, get) => ({
  user: null,
  loading: false,

  refresh: async () => {
    set({ loading: true });
    try {
      const u = await me();
      set({ user: u, loading: false });
      return u;
    } catch {
      // 401 时 client 拦截器会清 token 并跳登录页，这里只需要清用户
      set({ user: null, loading: false });
      return null;
    }
  },

  setUser: (u) => set({ user: u }),

  clear: () => {
    localStorage.removeItem(TOKEN_KEY);
    // 共用浏览器时不能把上一个账号的偏好留给下一个人
    clearLocalPrefs();
    set({ user: null });
  },

  isAdmin: () => get().user?.role === "admin",
}));

/** 是否持有登录 token（单机模式没有 token，但用户管理仍可用）。 */
export function hasToken(): boolean {
  return !!localStorage.getItem(TOKEN_KEY);
}
