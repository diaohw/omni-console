import { create } from "zustand";
import type { ConnConfig } from "../types";

interface ConnectionState {
  connections: ConnConfig[];
  setConnections: (list: ConnConfig[]) => void;
  addConnection: (cfg: ConnConfig) => void;
  updateConnection: (cfg: ConnConfig) => void;
  removeConnection: (id: string) => void;
}

/**
 * 连接列表的运行时镜像。
 *
 * 以服务端为唯一真源：不落 localStorage，也不在启动时先渲染旧快照。
 * TanStack Query 负责取数与缓存，成功后镜像到这里，供 15 处「按 id 同步查找」的
 * 消费点使用；请求失败时保留本次会话上一次成功的结果，但不跨会话复用。
 */
export const useConnectionStore = create<ConnectionState>()((set) => ({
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
}));
