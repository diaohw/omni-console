/**
 * 编辑器内核（codingame 的 vscode 版 Monaco）的按需加载器。
 *
 * 为什么不在 main.tsx 里静态 import：
 *   内核（@codingame/monaco-vscode-api 及其 service/extension override）minify 后
 *   占主 bundle 的 90%（7.2MB / 8.84MB），而项目自身业务代码只有 0.07MB（0.8%）。
 *   静态 import 会让「连接管理」这种根本不开编辑器的页面也先付 2.5MB(gzip) 的代价，
 *   并且 root.render 被 wrapper.start() 阻塞在 finally 里，首屏白屏时间 = 内核加载时间。
 *   改成按需加载后：首屏只带 UI 骨架，进入真正用编辑器的页面时才拉内核。
 *
 * 为什么业务代码几乎不用改：
 *   业务侧只用 @monaco-editor/react 的 <Editor>，它从 loader 取 monaco 实例。
 *   这里在内核就绪后调 loader.config({ monaco })，业务侧照旧写 <Editor>。
 *
 * 三条硬约束（都是踩过的坑，勿改）：
 *   1. MonacoVscodeApiWrapper.start() 全局只能执行一次，且必须早于任何编辑器创建；
 *   2. useWorkerFactory 必须在 start() 之前调用，否则扩展宿主 worker 不会起来，
 *      JSON 校验、tmGrammar 分词、主题都会静默失效；
 *   3. loader.config({ monaco }) 必须早于任何 <Editor> 的 loader.init()，
 *      否则 @monaco-editor/react 会去 CDN 拉一份自己的 monaco —— 离线环境直接白屏，
 *      而且两份实例会让 LSP 注册的 provider 互相看不见。所以用 LazyEditor 门控。
 *
 * worker 入口必须显式给出：m-l-c 默认工厂写的是 `new URL('@codingame/...', import.meta.url)`，
 * 该模块会被 esbuild 预构建，裸标识符留在 deps 产物里按 .vite/deps 解析，
 * 扩展宿主 worker 会拿到 SPA fallback 的 index.html（MIME 不对，起不来）。
 * `?worker&url` 走 Vite 的 worker 管线，才是正确形态。
 */
import type * as MonacoEditorApi from "@codingame/monaco-vscode-editor-api";
import { useThemeStore } from "../stores/themeStore";

export type EditorKernel = {
  monaco: typeof MonacoEditorApi;
};

let kernelPromise: Promise<EditorKernel> | null = null;

/**
 * 幂等：全局只初始化一次，多处并发调用共享同一个 promise。
 * 失败会清空缓存，允许下次进入编辑器时重试。
 */
export function ensureEditorKernel(): Promise<EditorKernel> {
  if (!kernelPromise) {
    kernelPromise = boot().catch((err) => {
      kernelPromise = null;
      throw err;
    });
  }
  return kernelPromise;
}

async function boot(): Promise<EditorKernel> {
  const [monacoNs, editorWorkerMod, extHostWorkerMod, textMateWorkerMod] = await Promise.all([
    import("@codingame/monaco-vscode-editor-api"),
    import("@codingame/monaco-vscode-editor-api/esm/vs/editor/editor.worker?worker&url"),
    import("@codingame/monaco-vscode-api/workers/extensionHost.worker?worker&url"),
    import("@codingame/monaco-vscode-textmate-service-override/worker?worker&url"),
  ]);

  // 语言类扩展必须在 start() 之前 import：enableExtHostWorker 起来后才会去激活它们。
  await import("@codingame/monaco-vscode-sql-default-extension");
  await import("@codingame/monaco-vscode-json-default-extension");

  const { MonacoVscodeApiWrapper } = await import("monaco-languageclient/vscodeApiWrapper");
  // 注意这里取的是 m-l-c 包装过的 Worker 类（带 url 字段），不是浏览器的全局 Worker：
  // monacoWorkerFactory 的 loader 返回值要求满足它自己的 Worker 类型。
  const { useWorkerFactory, Worker: KernelWorker } = await import("monaco-languageclient/workerFactory");
  const { loader } = await import("@monaco-editor/react");

  const monaco = monacoNs as unknown as typeof MonacoEditorApi;
  const editorWorkerUrl = editorWorkerMod.default as string;
  const extensionHostWorkerUrl = extHostWorkerMod.default as string;
  const textMateWorkerUrl = textMateWorkerMod.default as string;

  // 先喂给 @monaco-editor/react 的 loader，避免它自己去 CDN 拿 monaco。
  loader.config({ monaco: monaco as unknown as typeof import("monaco-editor") });

  const workerFactory = () => {
    // worker 脚本内部再 import 时会带当时的依赖哈希，浏览器命中旧缓存会拿到过期版本，
    // dev 下加随机 query 强制换 key（Vite 否则只能回 504 Outdated Request）。
    const mk = (url: string) => {
      const target = new URL(url, import.meta.url);
      if (import.meta.env.DEV) target.searchParams.set("_w", String(Date.now()));
      return new KernelWorker(target, { type: "module" });
    };
    // useWorkerFactory 是 monaco-languageclient 的普通函数（只是名字以 use 开头），不是 React hook
    // eslint-disable-next-line react-hooks/rules-of-hooks
    useWorkerFactory({
      workerLoaders: {
        editorWorkerService: () => mk(editorWorkerUrl),
        extensionHostWorkerMain: () => mk(extensionHostWorkerUrl),
        TextMateWorker: () => mk(textMateWorkerUrl),
      },
    });
  };

  const wrapper = new MonacoVscodeApiWrapper({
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

  await wrapper.start();

  // 编辑器主题统一在这里下发：页面级的 theme 属性在编辑器挂载时若主题服务尚未登记
  // 对应主题，会被打回 vs（浅色），深色页面就出现一块白底编辑器。
  // 所以除了立即设置，还在就绪后的短窗口内补两次，等主题扩展/服务就绪后兜住。
  const applyTheme = () => {
    try {
      monaco.editor.setTheme(useThemeStore.getState().dark ? "vs-dark" : "vs");
    } catch {
      // 服务层还没完全就绪，交给后面的补丁重试
    }
  };
  applyTheme();
  window.setTimeout(applyTheme, 300);
  window.setTimeout(applyTheme, 1200);
  // 用户切主题时同步给所有已存活的编辑器
  useThemeStore.subscribe((state, prev) => {
    if (state.dark !== prev.dark) applyTheme();
  });

  // 调试用：dev 下暴露内核，便于控制台核查语法/主题/语言服务是否真的就位。
  if (import.meta.env.DEV) {
    (window as any).__omniMonaco = monaco;
  }

  // 体检着色与 JSON 校验：内核"能开"不等于语言服务"到位"，结果在 dev 下挂到 __omniProbe
  void import("./editorKernelProbe")
    .then(({ runEditorKernelProbe }) => runEditorKernelProbe())
    .then((report) => {
      if (import.meta.env.DEV) (window as any).__omniProbe = report;
    })
    .catch((err) => console.warn("[omni] 编辑器内核体检失败", err));

  console.info("[omni] vscode api wrapper started");
  return { monaco };
}
