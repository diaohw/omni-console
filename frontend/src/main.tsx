import React from "react";
import ReactDOM from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import { QueryClientProvider } from "@tanstack/react-query";
import { ConfigProvider, App as AntApp } from "antd";
import zhCN from "antd/locale/zh_CN";
import { buildAntdTheme } from "./theme/antdTheme";
import { loader } from "@monaco-editor/react";
// 编辑器内核改用 codingame 的 vscode 版 Monaco：monaco-languageclient 的服务层要求同一份实例，
// 否则 LSP 注册的 provider 与编辑器各自持有一份 monaco，互相看不见。
import * as monaco from "@codingame/monaco-vscode-editor-api";
import "@codingame/monaco-vscode-sql-default-extension";
import "@codingame/monaco-vscode-json-default-extension";
import { MonacoVscodeApiWrapper } from "monaco-languageclient/vscodeApiWrapper";
import { useWorkerFactory, Worker } from "monaco-languageclient/workerFactory";
// worker 入口显式给出：m-l-c 默认工厂写的是 `new URL('@codingame/...', import.meta.url)`，
// 该模块会被 esbuild 预构建，裸标识符留在 deps 产物里按 .vite/deps 解析，
// 扩展宿主 worker 会拿到 SPA fallback 的 index.html（MIME 不对，起不来），
// 于是 JSON 校验、tmGrammar 分词与主题全部失效。`?worker&url` 走 Vite 的 worker 管线。
import editorWorkerUrl from "@codingame/monaco-vscode-editor-api/esm/vs/editor/editor.worker?worker&url";
import extensionHostWorkerUrl from "@codingame/monaco-vscode-api/workers/extensionHost.worker?worker&url";
import textMateWorkerUrl from "@codingame/monaco-vscode-textmate-service-override/worker?worker&url";
import App from "./App";
import ErrorBoundary from "./components/ErrorBoundary";
import EngineGate from "./components/layout/EngineGate";
import ToastBridge from "./components/ToastBridge";
import { queryClient } from "./api/queryClient";
import { useThemeStore } from "./stores/themeStore";
import { runEditorKernelProbe } from "./lib/editorKernelProbe";
import "./index.css";

// Monaco 本地化：内核来自 codingame 的 vscode 版 Monaco，worker 由 monaco-languageclient 的
// 默认工厂按需创建（Vite 通过 import.meta.url 打包），不依赖 CDN，满足 Tauri 离线环境。
loader.config({ monaco: monaco as unknown as typeof import("monaco-editor") });

// monaco-vscode-api 的服务层初始化：全局只能一次，且必须在任何编辑器创建之前完成。
// 失败也照常渲染，只是 SQL 语言服务不可用，不让它拖垮整个界面。
const workerFactory = () => {
  // dev 下给 worker 入口加一个随机 query：worker 脚本内部再 import 时会带当时依赖预构建的
  // ?v=哈希，浏览器命中的旧缓存会拿到过期版本，Vite 只能回 504 Outdated Request。
  const mk = (url: string) => {
    const target = new URL(url, import.meta.url);
    if (import.meta.env.DEV) target.searchParams.set("_w", String(Date.now()));
    return new Worker(target, { type: "module" });
  };
  useWorkerFactory({
    workerLoaders: {
      editorWorkerService: () => mk(editorWorkerUrl),
      extensionHostWorkerMain: () => mk(extensionHostWorkerUrl),
      TextMateWorker: () => mk(textMateWorkerUrl),
    },
  });
};

const apiWrapper = new MonacoVscodeApiWrapper({
  $type: "extended",
  viewsConfig: { $type: "EditorService" },
  monacoWorkerFactory: workerFactory,
  advanced: {
    // 语言类扩展（JSON 校验、SQL 语法高亮）必须跑在扩展宿主里才会激活。
    enableExtHostWorker: true,
  },
  userConfiguration: {
    json: JSON.stringify({
      // 关闭基于单词的补全，避免和 LSP 候选混在一起
      "editor.wordBasedSuggestions": "off",
    }),
  },
});

// 调试用：dev 下暴露内核，便于控制台核查语法/主题/语言服务是否真的就位。
if (import.meta.env.DEV) {
  (window as any).__omniMonaco = monaco;
}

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

  // 编辑器主题统一在这里下发：页面级的 theme 属性在编辑器挂载时若主题服务尚未登记
  // 对应主题，会被打回 vs（浅色），深色页面就出现一块白底编辑器。
  // 所以除了立即设置，还在挂载后的短窗口内补两次，等主题扩展/服务就绪后兜住。
  React.useEffect(() => {
    const target = dark ? "vs-dark" : "vs";
    const apply = () => {
      try {
        monaco.editor.setTheme(target);
      } catch {
        // 服务层还没就绪，等重试
      }
    };
    apply();
    const t1 = window.setTimeout(apply, 300);
    const t2 = window.setTimeout(apply, 1200);
    return () => {
      window.clearTimeout(t1);
      window.clearTimeout(t2);
    };
  }, [dark]);

  return (
    <ConfigProvider locale={zhCN} theme={buildAntdTheme(active)}>
      <AntApp>
        <ToastBridge />
        <QueryClientProvider client={queryClient}>
          <ErrorBoundary>
            <BrowserRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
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
apiWrapper
  .start()
  .then(() => {
    console.info("[omni] vscode api wrapper started");
    try {
      monaco.editor.setTheme(useThemeStore.getState().dark ? "vs-dark" : "vs");
    } catch (err) {
      console.warn("[omni] 设置编辑器主题失败", err);
    }
    // 体检着色与 JSON 校验：内核"能开"不等于语言服务"到位"，结果在 dev 下挂到 __omniProbe
    void runEditorKernelProbe().then((report) => {
      if (import.meta.env.DEV) (window as any).__omniProbe = report;
    });
  })
  .catch((err) => console.error("[vscode-api] 服务初始化失败，SQL 语言服务不可用", err))
  .finally(() => {
    root.render(
      <React.StrictMode>
        <Root />
      </React.StrictMode>
    );
  });
