import React from "react";
import ReactDOM from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import { QueryClientProvider } from "@tanstack/react-query";
import { ConfigProvider, App as AntApp } from "antd";
import zhCN from "antd/locale/zh_CN";
import { buildAntdTheme } from "./theme/antdTheme";
import { loader } from "@monaco-editor/react";
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import "monaco-editor/esm/vs/basic-languages/sql/sql.contribution";
import "monaco-editor/esm/vs/language/json/monaco.contribution";
// editor.api 是精简版，不含补全/悬停等编辑器贡献；显式引入，否则 SQL 补全与提示不会弹出
import "monaco-editor/esm/vs/editor/contrib/suggest/browser/suggestController";
import "monaco-editor/esm/vs/editor/contrib/snippet/browser/snippetController2";
import App from "./App";
import ErrorBoundary from "./components/ErrorBoundary";
import ToastBridge from "./components/ToastBridge";
import { queryClient } from "./api/queryClient";
import { useThemeStore } from "./stores/themeStore";
import "./index.css";

// Monaco 本地化：按需引入编辑器 API + sql/json 语言，使用本地打包避免 CDN 依赖（Tauri 离线环境必需）。
loader.config({ monaco });

function Root() {
  const dark = useThemeStore((s) => s.dark);
  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);

  React.useEffect(() => {
    const el = document.documentElement;
    el.dataset.theme = dark ? "dark" : "light";
    el.style.colorScheme = dark ? "dark" : "light";
  }, [dark]);

  // 跟随系统时监听系统主题变化
  React.useEffect(() => {
    if (mode !== "system") return;
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => setMode("system");
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [mode, setMode]);

  return (
    <ConfigProvider locale={zhCN} theme={buildAntdTheme(dark)}>
      <AntApp>
        <ToastBridge />
        <QueryClientProvider client={queryClient}>
          <ErrorBoundary>
            <BrowserRouter>
              <App />
            </BrowserRouter>
          </ErrorBoundary>
        </QueryClientProvider>
      </AntApp>
    </ConfigProvider>
  );
}

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <Root />
  </React.StrictMode>
);
