import { useEffect, useState } from "react";
import { http } from "./client";

/** 方言支持的对象能力（后端下发，前端据此决定树里显示哪些节点）。 */
export interface DialectSupports {
  schema: boolean;
  view: boolean;
  matview: boolean;
  function: boolean;
  procedure: boolean;
  trigger: boolean;
  check: boolean;
  userMgr: boolean;
  ddl: boolean;
  query: boolean;
}

export interface DialectCapability {
  type: string;
  label: string;
  category: string; // database / middleware / nosql
  supports: DialectSupports;
  labels?: Record<string, string>;
  /** 标识符引用风格：backtick（MySQL）/ double（PG） */
  quote?: string;
}

/** 大类 → 类型 → 能力 */
export type DialectCaps = Record<string, Record<string, DialectCapability>>;

const EMPTY: DialectCapability = {
  type: "",
  label: "",
  category: "",
  supports: {
    schema: false,
    view: false,
    matview: false,
    function: false,
    procedure: false,
    trigger: false,
    check: false,
    userMgr: false,
    ddl: false,
    query: false,
  },
  labels: {},
  quote: "double",
};

let cache: DialectCaps | null = null;

export async function listDialects(): Promise<DialectCaps> {
  if (cache) return cache;
  const { data } = await http.get<DialectCaps>("/dialects");
  cache = data ?? {};
  return cache;
}

/** 按连接类型取能力（未加载完成时返回全 false 的占位）。 */
export function capsOf(caps: DialectCaps | null, type?: string): DialectCapability {
  if (!caps || !type) return EMPTY;
  for (const group of Object.values(caps)) {
    if (group[type]) return group[type];
  }
  return { ...EMPTY, type };
}

/** 全局只加载一次（模块级缓存），组件用这个 hook 拿能力。 */
export function useDialectCaps(type?: string): DialectCapability {
  const [caps, setCaps] = useState<DialectCaps | null>(cache);
  useEffect(() => {
    if (cache) {
      setCaps(cache);
      return;
    }
    listDialects()
      .then(setCaps)
      .catch(() => setCaps({}));
  }, []);
  return capsOf(caps, type);
}
