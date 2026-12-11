import axios from "axios";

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

// 注入鉴权 token（若已配置）。
http.interceptors.request.use((config) => {
  const token = localStorage.getItem("omni.auth.token");
  if (token) {
    config.headers.Authorization = `Bearer ${token}`;
  }
  // 表级接口自动带上当前库（PostgreSQL 跨库需要）
  const db = localStorage.getItem("omni.currentDb");
  const url = config.url ?? "";
  const globalScoped =
    url.includes("/databases") || url.includes("/schemas") || url.includes("/stats");
  if (db && url.startsWith("/database/") && !globalScoped) {
    config.params = { ...(config.params ?? {}), database: db };
  }
  return config;
});

// 未授权时跳转登录页。
http.interceptors.response.use(
  (res) => res,
  (error) => {
    const status = error.response?.status;
    const isLogin = error.config?.url?.includes("/auth/login");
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
  { label: "达梦 DM", value: "dm" },
  { label: "Redis", value: "redis" },
  { label: "MongoDB", value: "mongodb" },
  { label: "Elasticsearch", value: "elasticsearch" },
  { label: "Kafka", value: "kafka" },
  { label: "RabbitMQ", value: "rabbitmq" },
  { label: "Zookeeper", value: "zookeeper" },
  { label: "SSH", value: "ssh" },
];
