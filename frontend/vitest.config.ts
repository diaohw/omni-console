import { defineConfig } from "vitest/config";

// 只测纯函数（分词、URL 解析、DDL 模板）：不需要 DOM，用 node 环境跑得最快
export default defineConfig({
  test: {
    include: ["src/**/*.test.ts"],
    environment: "node",
  },
});
