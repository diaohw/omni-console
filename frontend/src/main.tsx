import React from "react";
import ReactDOM from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import { QueryClientProvider } from "@tanstack/react-query";
import { ConfigProvider, App as AntApp } from "antd";
import zhCN from "antd/locale/zh_CN";
import { buildAntdTheme } from "./theme/antdTheme";
import App from "./App";
import ErrorBoundary from "./components/ErrorBoundary";
import EngineGate from "./components/layout/EngineGate";
import ToastBridge from "./components/ToastBridge";
import SafetyConfirmBridge from "./components/SafetyConfirmBridge";
import { queryClient } from "./api/queryClient";
import { useThemeStore } from "./stores/themeStore";
import { ensureEditorKernel } from "./lib/editorKernel";
import { dropLegacyCurrentDb } from "./lib/currentDb";
import "./index.css";

// 「当前库」已改为按连接分开存，旧版本留下的全局值属于哪个连接已不可考，
// 启动时清掉，免得它继续被误用到别的连接上。
dropLegacyCurrentDb();

// 编辑器内核（monaco + vscode 服务层）minify 后占主 bundle 的 90%，这里只做后台预热：
// 首屏渲染不再等它（原来 root.render 被 wrapper.start().finally() 挡住，白屏时间 = 内核下载时间），
// 真正用到编辑器的页面由 LazyEditor 门控，等内核就绪再挂载。
// 初始化失败不影响主界面，只有编辑器页面的语言服务不可用。
void ensureEditorKernel().catch((err) =>
  console.error("[vscode-api] 服务初始化失败，SQL 语言服务不可用", err)
);

function Root() {
  const dark = useThemeStore((s) => s.dark);
  const active = useThemeStore((s) => s.active);
  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);

  React.useEffect(() => {
    const el = document.documentElement;
    // 主题 id 直接落到 data-theme，index.css 为每套主题准备了同名变量块
    el.dataset.theme = active;
    el.style.colorScheme = dark ? "dark" : "light";
  }, [active, dark]);

  // 跟随系统时监听系统主题变化
  React.useEffect(() => {
    if (mode !== "system") return;
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => setMode("system");
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [mode, setMode]);

  // 编辑器主题不再在这里下发：内核是按需加载的，这个 effect 跑起来时内核可能还没有实例，
  // 硬调用会触发一次没必要的内核加载。现在由 lib/editorKernel.ts 在内核就绪后统一设置，
  // 并订阅主题变化同步给所有已存活的编辑器。

  return (
    <ConfigProvider locale={zhCN} theme={buildAntdTheme(active)}>
      <AntApp>
        <ToastBridge />
        <SafetyConfirmBridge />
        <QueryClientProvider client={queryClient}>
          <ErrorBoundary>
            <BrowserRouter>
              <EngineGate>
                <App />
              </EngineGate>
            </BrowserRouter>
          </ErrorBoundary>
        </QueryClientProvider>
      </AntApp>
    </ConfigProvider>
  );
}

const root = ReactDOM.createRoot(document.getElementById("root")!);
root.render(
  <React.StrictMode>
    <Root />
  </React.StrictMode>
);
