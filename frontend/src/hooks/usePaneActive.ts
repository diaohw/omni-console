import { useContext } from "react";
import { TabPaneContext } from "../components/layout/TabPaneContext";

/**
 * 当前页面所在的标签是否处于激活态。
 *
 * KeepAlive 下非激活标签仍然挂载，挂载时注册的全局监听（window 级快捷键等）
 * 会继续生效 —— 在别的标签里按 Ctrl+S 结果存到了后台的 Redis 编辑器，就是这种情况。
 * 把这些 effect 写成 `if (!active) return;` 并依赖 active，
 * 就等价于「切走即解绑、切回再绑」。
 */
export function usePaneActive(): boolean {
  return useContext(TabPaneContext);
}
