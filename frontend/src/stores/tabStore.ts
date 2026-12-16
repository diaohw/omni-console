import { create } from "zustand";
import { persist } from "zustand/middleware";

/** 顶部已打开连接的标签：一个连接一个 tab，各自独立 */
export type WorkspaceTab = {
  /** 连接 id，同时作为 tab 主键 */
  id: string;
  /** 路由前缀：sql / redis / mongo / es / kafka / rabbitmq / zk / terminal */
  route: string;
  name: string;
  type: string;
  host: string;
  port: number | string;
  /** 该标签最后一次停留的路径（SQL 的子页 design/er 也靠它还原） */
  lastPath?: string;
};

interface TabState {
  tabs: WorkspaceTab[];
  /** 打开连接时调用：已存在则只更新名称等信息，不改变顺序，也不覆盖 lastPath */
  open: (tab: Omit<WorkspaceTab, "lastPath">) => void;
  /** 记录标签当前停留的路径 */
  setLastPath: (id: string, path: string) => void;
  close: (id: string) => void;
  closeOthers: (id: string) => void;
  closeAll: () => void;
}

/**
 * 已打开连接的标签栏状态。持久化到 localStorage：
 * 刷新/重启后标签还在，当前路由决定哪个标签是激活态。
 */
export const useTabStore = create<TabState>()(
  persist(
    (set) => ({
      tabs: [],

      open: (tab) =>
        set((s) =>
          s.tabs.some((t) => t.id === tab.id)
            ? { tabs: s.tabs.map((t) => (t.id === tab.id ? { ...t, ...tab } : t)) }
            : { tabs: [...s.tabs, tab] }
        ),

      setLastPath: (id, path) =>
        set((s) => ({
          tabs: s.tabs.map((t) => (t.id === id && t.lastPath !== path ? { ...t, lastPath: path } : t)),
        })),

      close: (id) => set((s) => ({ tabs: s.tabs.filter((t) => t.id !== id) })),

      closeOthers: (id) => set((s) => ({ tabs: s.tabs.filter((t) => t.id === id) })),

      closeAll: () => set({ tabs: [] }),
    }),
    { name: "omni-console.tabs" }
  )
);
