import { QueryClient } from "@tanstack/react-query";

/**
 * 全局查询客户端。
 *
 * 约定：
 * - 连接、分组这类「低频变更、多页面共用」的数据统一由 TanStack Query 持有，
 *   组件不再各自 useEffect 拉一次。
 * - 写操作后只做 invalidateQueries，由查询层负责重新取数与去重，
 *   避免各页面手工 setState 造成状态漂移。
 */
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // 本地引擎响应极快，30 秒内的重复进入不必重新取数
      staleTime: 30_000,
      // 引擎不可达时不要连打三次
      retry: 1,
      refetchOnWindowFocus: false,
    },
    mutations: {
      retry: 0,
    },
  },
});

/** 查询键集中定义，避免各页面手写字符串导致缓存分裂 */
export const queryKeys = {
  connections: ["connections"] as const,
  groups: ["groups"] as const,
};