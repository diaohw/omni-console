import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createConnection,
  deleteConnection,
  listConnections,
  updateConnection,
} from "../api/connections";
import { queryKeys } from "../api/queryClient";
import { useConnectionStore } from "../stores/connectionStore";
import type { ConnConfig } from "../types";

/**
 * 连接列表的唯一取数入口。
 *
 * 数据流：
 *   TanStack Query（缓存/去重/失效重取） → 镜像写入 zustand → 各页面同步读取
 *
 * 之所以还要镜像进 zustand：SqlWorkbench、SchemaTree、七个能力域页面共 15 处
 * 都是「同步按 id 查找」的用法，改成异步 hook 会引入大量 loading 分支；
 * 镜像后它们不需要任何改动，而取数与失效逻辑只有一份。
 *
 * 只在 AppLayout 挂载一次即可，其余页面读 store。
 */
export function useConnectionsQuery() {
  const setConnections = useConnectionStore((s) => s.setConnections);
  const setLoadError = useConnectionStore((s) => s.setLoadError);
  const query = useQuery({
    queryKey: queryKeys.connections,
    queryFn: listConnections,
  });

  useEffect(() => {
    if (query.data) setConnections(query.data);
  }, [query.data, setConnections]);

  // 记录失败原因（尤其 403）：页面据此区分「没有权限」和「还没有连接」
  useEffect(() => {
    if (!query.error) {
      setLoadError(null);
      return;
    }
    const e = query.error as { response?: { status?: number; data?: { error?: string } }; message?: string };
    setLoadError({
      status: e?.response?.status,
      message: e?.response?.data?.error || e?.message || "加载失败",
    });
  }, [query.error, setLoadError]);

  return query;
}

/** 手动刷新连接列表（侧边栏右键「刷新」等） */
export function useRefreshConnections() {
  const qc = useQueryClient();
  return () => qc.invalidateQueries({ queryKey: queryKeys.connections });
}

/** 新建连接 */
export function useCreateConnection() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: createConnection,
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.connections }),
  });
}

/** 更新连接（保存、移动分组都走这里） */
export function useUpdateConnection() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: updateConnection,
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.connections }),
  });
}

/** 删除连接 */
export function useDeleteConnection() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: deleteConnection,
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.connections }),
  });
}

/** 按 id 取连接（已由 useConnectionsQuery 镜像进 store，这里保持同步语义） */
export function useConnectionById(id?: string): ConnConfig | undefined {
  return useConnectionStore((s) => (id ? s.connections.find((c) => c.id === id) : undefined));
}