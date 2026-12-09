import { defineConfig } from "vite";
import type { Plugin } from "vite";
import react from "@vitejs/plugin-react";
import monacoEditorPluginModule from "vite-plugin-monaco-editor";
import codeInspectorPluginModule from "vite-plugin-code-inspector";

// CJS 插件在 Vite 5 下默认导入拿到 exports 对象，显式取 .default 做 interop。
const monacoEditorPlugin = (monacoEditorPluginModule as any).default ?? monacoEditorPluginModule;
const codeInspectorPlugin = (codeInspectorPluginModule as any).default ?? codeInspectorPluginModule;

/**
 * code-inspector 注入的 data-v-inspector 是「相对 process.cwd() 的路径」，
 * IDE 打开时会基于 IDE 自身工作目录解析，容易拼成错误路径（如 D:\Tencent\CodeBuddy\src\...）。
 * 这里把它替换为绝对路径，确保点击能定位到真实文件。
 */
function codeInspectorAbsolutePath(): Plugin {
  return {
    name: "code-inspector-absolute-path",
    enforce: "post",
    transform(code, id) {
      if (!code.includes("data-v-inspector")) return;
      const absPath = id.split("?")[0].replace(/\\/g, "/");
      // 兼容 JSX 编译后的对象属性形式 `"data-v-inspector": "path:line:col"` 与 HTML 属性形式。
      return code.replace(/("?data-v-inspector"?\s*[:=]\s*")([^"]+)(")/g, (whole, pre, val, post) => {
        const mm = /^(.*?):(\d+):(\d+)$/.exec(val);
        if (!mm) return whole;
        return `${pre}${absPath}:${mm[2]}:${mm[3]}${post}`;
      });
    },
  };
}

export default defineConfig({
  plugins: [
    react(),
    monacoEditorPlugin({
      languageWorkers: ["editorWorkerService", "json"],
    }),
    codeInspectorPlugin({
      toggleButtonPos: "bottom-right",
    }),
    codeInspectorAbsolutePath(),
  ],
  // antd 的 DatePicker（@rc-component/picker）是动态 import dayjs，Vite 静态扫描扫不到，
  // 显式预构建，避免 dev 模式报 "Could not resolve dayjs"。
  optimizeDeps: {
    include: ["dayjs"],
  },
  server: {
    host: "0.0.0.0",
    port: 5173,
    allowedHosts: true,
    proxy: {
      "/api": {
        target: "http://127.0.0.1:18000",
        changeOrigin: true,
      },
      "/ws": {
        target: "ws://127.0.0.1:18000",
        ws: true,
      },
    },
  },
});
