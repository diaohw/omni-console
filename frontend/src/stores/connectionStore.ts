import { create } from "zustand";
import { persist } from "zustand/middleware";
import type { ConnConfig } from "../types";

interface ConnectionState {
  connections: ConnConfig[];
  setConnections: (list: ConnConfig[]) => void;
  addConnection: (cfg: ConnConfig) => void;
  updateConnection: (cfg: ConnConfig) => void;
  removeConnection: (id: string) => void;
}

// 本地持久化兜底：引擎 API 未就绪时，前端仍可独立演示连接管理。
export const useConnectionStore = create<ConnectionState>()(
  persist(
    (set) => ({
      connections: [],
      setConnections: (list) => set({ connections: list }),
      addConnection: (cfg) =>
        set((s) => ({ connections: [...s.connections, cfg] })),
      updateConnection: (cfg) =>
        set((s) => ({
          connections: s.connections.map((c) => (c.id === cfg.id ? cfg : c)),
        })),
      removeConnection: (id) =>
        set((s) => ({
          connections: s.connections.filter((c) => c.id !== id),
        })),
    }),
    { name: "omni-console.connections" }
  )
);
