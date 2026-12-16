import { createContext } from "react";

/**
 * 当前页面所在的标签是否处于激活态。
 * KeepAlive 会把所有打开的标签同时挂载，只有激活的那个能把
 * 「当前位置/操作」投递到顶栏，否则多个标签会往同一个槽位里塞东西。
 */
export const TabPaneContext = createContext(true);
