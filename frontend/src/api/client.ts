import axios from "axios";
import { useEngineStore } from "../stores/engineStore";
import { getConnDb } from "../lib/currentDb";
import { setupSafetyInterceptor } from "./safety";

declare module "axios" {
  export interface AxiosRequestConfig<D = any, P = any> {
    /**
     * 仅代表本次业务请求失败（例如 InfluxDB 慢查询超时），不代表引擎宕机。
     * 置为 true 时，失败/超时不会计入全局引擎可用性判定。
     */
    skipEngineFailure?: boolean;
    /**
     * 业务层已经用统一确认框问过用户了（高危表操作等）。
     * 服务端若仍返回 428，直接兑换一次性令牌重放，不再弹第二道确认。
     */
    omniPreConfirmed?: boolean;
  }
}

// 检测是否运行在 Tauri 桌面壳内。
const isTauri =
  typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;

// HTTP 客户端：Tauri 端直连 sidecar(127.0.0.1:18000)，Web 端走 vite 代理/同源。
// 大文件分块上传用 fetch 直传 Blob 字节流，需要拿到同一套基址。
export const API_BASE = isTauri ? "http://127.0.0.1:18000/api" : "/api";

export const http = axios.create({
  baseURL: API_BASE,
  timeout: 30000,
});

// 写入安全网关：自动附带只读解锁令牌；处理生产/高危操作的二次确认与重放。
setupSafetyInterceptor(http);

// 注入鉴权 token（若已配置）。
http.interceptors.request.use((config) => {
  const token = localStorage.getItem("omni.auth.token");
  if (token) {
    config.headers.Authorization = `Bearer ${token}`;
  }
  // 表级接口自动带上「这个连接自己的」当前库（PostgreSQL 跨库需要）。
  // 必须按 URL 里的连接 ID 取，不能读全局值：多连接/多标签共存时全局值会串台，
  // 把 A 连接的库名发给 B 连接，后端只会回 500（库不存在）。
  const url = config.url ?? "";
  const connMatch = /^\/database\/([^/?#]+)/.exec(url);
  const globalScoped =
    url.includes("/databases") || url.includes("/schemas") || url.includes("/stats");
  // 调用方显式传了 database（例如导出弹窗里选了另一个连接/库）就不要再覆盖
  const hasDbParam = config.params && Object.prototype.hasOwnProperty.call(config.params, "database");
  if (connMatch && !globalScoped && !hasDbParam) {
    const db = getConnDb(decodeURIComponent(connMatch[1]));
    if (db) config.params = { ...(config.params ?? {}), database: db };
  }
  return config;
});

// 未授权时跳转登录页；顺带把「引擎是否还活着」记进全局状态。
http.interceptors.response.use(
  (res) => {
    useEngineStore.getState().markOk();
    return res;
  },
  (error) => {
    const status = error.response?.status;
    const isLogin = error.config?.url?.includes("/auth/login");
    // 业务错误（后端回了 JSON {"error": ...}）是某个连接/操作失败，不代表引擎宕机，
    // 不能计入全局故障次数，否则 SSH 认证失败会把整页「引擎未响应」遮罩打出来反复闪。
    const data = error.response?.data;
    const businessError =
      !!data && typeof data === "object" && typeof data.error === "string";
    // 没有 response = 连接被拒/超时；5xx 且无业务错误体 = 代理/后端真的不可用
    const engineDown = !error.response || (status >= 500 && !businessError);
    // 长查询等业务请求显式标记后，超时/失败只影响当前操作，不把引擎标为不可用
    if (engineDown && error.config?.skipEngineFailure !== true) {
      const reason = error.response
        ? `HTTP ${status}`
        : error.code === "ECONNABORTED"
          ? "请求超时"
          : "连不上引擎";
      useEngineStore.getState().markFail(reason);
    }
    if (status === 401 && !isLogin) {
      localStorage.removeItem("omni.auth.token");
      if (typeof window !== "undefined" && !window.location.pathname.includes("/login")) {
        window.location.href = "/login";
      }
    }
    return Promise.reject(error);
  }
);

export const CONN_TYPE_OPTIONS: { label: string; value: string }[] = [
  { label: "MySQL", value: "mysql" },
  { label: "PostgreSQL", value: "postgresql" },
  { label: "ClickHouse", value: "clickhouse" },
  { label: "达梦 DM", value: "dm" },
  { label: "Redis", value: "redis" },
  { label: "MongoDB", value: "mongodb" },
  { label: "Elasticsearch", value: "elasticsearch" },
  { label: "InfluxDB", value: "influxdb" },
  { label: "Kafka", value: "kafka" },
  { label: "RabbitMQ", value: "rabbitmq" },
  { label: "RocketMQ", value: "rocketmq" },
  { label: "MQTT", value: "mqtt" },
  { label: "Zookeeper", value: "zookeeper" },
  { label: "SSH", value: "ssh" },
];
