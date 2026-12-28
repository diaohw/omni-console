import { create } from "zustand";
import type { ConnConfig } from "../types";

interface ConnectionState {
  connections: ConnConfig[];
  /** 最近一次连接列表请求的失败信息；403 表示当前账号没有查看连接的权限 */
  loadError: { status?: number; message: string } | null;
  setConnections: (list: ConnConfig[]) => void;
  setLoadError: (err: { status?: number; message: string } | null) => void;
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
 *
 * loadError 单独记录失败原因：没有它，权限不足（403）会和「一条连接都没有」一样
 * 落到空态，把用户引导去「创建第一个连接」。
 */
export const useConnectionStore = create<ConnectionState>()((set) => ({
  connections: [],
  loadError: null,
  setConnections: (list) => set({ connections: list }),
  setLoadError: (err) => set({ loadError: err }),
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
