import { defineConfig } from "vite";
import type { Plugin } from "vite";
import react from "@vitejs/plugin-react";
import codeInspectorPluginModule from "vite-plugin-code-inspector";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

// CJS 插件在 Vite 5 下默认导入拿到 exports 对象，显式取 .default 做 interop。
const codeInspectorPlugin = (codeInspectorPluginModule as any).default ?? codeInspectorPluginModule;

const rootDir = fileURLToPath(new URL("./", import.meta.url));

// 版本号取自 package.json，构建期注入 __APP_VERSION__
const pkg = JSON.parse(fs.readFileSync(path.join(rootDir, "package.json"), "utf8")) as {
  version: string;
};

/**
 * 版本号注入的 dev 兜底。
 *
 * vite 5 的 define 只在 build 生效：内置 vite:define 插件在 serve 模式下直接 return
 * （见 node_modules/vite/dist，`if (!ssr && !isBuild) return`），dev 模式下源码里的
 * __APP_VERSION__ 会原样留在产物里，侧栏一展开就抛 ReferenceError。
 * 这里补一层 transform，dev / build 都替换，保证两端取值一致。
 */
function appVersionDefine(version: string): Plugin {
  const literal = JSON.stringify(version);
  return {
    name: "app-version-define",
    enforce: "post",
    transform(code, id) {
      if (id.includes("/node_modules/") || !code.includes("__APP_VERSION__")) return;
      // 只替换独立标识符，避免误伤字符串里出现的同名文本
      return { code: code.replace(/(?<![\w$.])__APP_VERSION__(?![\w$])/g, literal), map: null };
    },
  };
}

/**
 * 仅构建期生效：codingame 的包内部用无扩展名子路径互相引用
 * （如 '@codingame/monaco-vscode-api/vscode/vs/base/browser/cssValue'），
 * Rollup 不做 exports "*" 通配的后缀补全，会报 "failed to resolve import"。
 * dev 期不能启用：那会把子路径拉回源码、绕开 prebundle，出现两份 api 实例。
 */
function codingameSubpathResolver(): Plugin {
  return {
    name: "codingame-subpath-resolver",
    apply: "build",
    enforce: "pre",
    resolveId(source) {
      const [rawPath, ...queryParts] = source.split("?");
      const m = /^(@codingame\/[^/]+)\/(vscode\/.+|workers\/.+)$/.exec(rawPath);
      if (!m) return null;
      const [, pkg, sub] = m;
      const base = sub.startsWith("vscode/")
        ? path.join(rootDir, "node_modules", pkg, "vscode", "src", sub.slice("vscode/".length))
        : path.join(rootDir, "node_modules", pkg, sub);
      for (const ext of ["", ".js", ".ts"]) {
        const candidate = base + ext;
        if (fs.existsSync(candidate) && fs.statSync(candidate).isFile()) {
          const query = queryParts.length ? "?" + queryParts.join("?") : "";
          // 必须回正斜杠：Vite 自身解析出的 id 都是 posix 形式，
          // 这里若返回 Windows 反斜杠路径，同一个文件会同时以 'E:\a\b.js' 与 'E:/a/b.js'
          // 两个 id 进入模块图，被打包两份（monaco 的 registry 因此重复注册）。
          return candidate.replace(/\\/g, "/") + query;
        }
      }
      return null;
    },
  };
}

/**
 * codingame 的包在源码里用 `new URL('./x.json' | '../../external/.../onig.wasm' | './vscode/src/...html', import.meta.url)`
 * 定位扩展资源、oniguruma 运行时和扩展宿主 iframe。这些包会被依赖预构建，import.meta.url 变成
 * .vite/deps，相对路径全部落空（dev 下拿到 SPA fallback 的 index.html：wasm 报 magic word、iframe 起不来）。
 * 这里在预构建阶段把能落到真实文件的相对路径改写成 dev 下可直接访问的绝对路径；生产构建不走 optimizeDeps，不受影响。
 * Vite 8 的依赖优化器已改用 Rolldown，所以这里注册的是 Rolldown 风格的 load 插件（原 esbuild onLoad 的迁移）。
 */
function codingameExtensionResources(): Plugin {
  const filter =
    /monaco-vscode-(?:(?:sql|json|theme-defaults)-default-extension|textmate-service-override|extensions-service-override)[\\/].*\.js$/;
  const root = rootDir.replace(/\\/g, "/").replace(/\/$/, "");
  return {
    name: "codingame-extension-resources",
    load(id) {
      const file = id.split("?")[0];
      if (!filter.test(file)) return null;
      const pkg = /@codingame[\\/]([^\\/]+)[\\/]/.exec(file)?.[1];
      if (!pkg) return null;
      let code = fs.readFileSync(file, "utf8");
      code = code.replace(
        /new URL\(\s*(['"])(\.{1,2}\/[^'"]+)\1\s*,\s*import\.meta\.url\s*\)/g,
        (whole: string, quote: string, rel: string) => {
          const abs = path.resolve(path.dirname(file), rel);
          if (!fs.existsSync(abs) || !fs.statSync(abs).isFile()) return whole;
          const relFromRoot = path.relative(root, abs).replace(/\\/g, "/");
          return `new URL('/${relFromRoot}', import.meta.url)`;
        },
      );
      return { code, moduleType: "js" };
    },
  };
}

/**
 * 扩展宿主 iframe 自带 CSP 内联脚本 + 规定了 sha256 哈希，Vite 一旦按 HTML 入口处理
 * （注入 /@vite/client、改写脚本）就会触发 CSP 违规，iframe 里的 bootstrap 不执行，
 * 扩展宿主永远连不上。这里在 Vite 内部中间件之前把它原样吐出去。
 */
function rawExtHostIframe(): Plugin {
  return {
    name: "raw-ext-host-iframe",
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = (req.url || "").split("?")[0];
        if (!url.endsWith("/webWorkerExtensionHostIframe.html")) return next();
        const file = path.join(rootDir, url.replace(/^\//, ""));
        if (!fs.existsSync(file)) return next();
        res.setHeader("Content-Type", "text/html; charset=utf-8");
        res.setHeader("Cache-Control", "no-store");
        res.end(fs.readFileSync(file));
      });
    },
  };
}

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
  // 版本号单一事实来源：package.json。侧栏等处只读 __APP_VERSION__，避免手改遗漏。
  // 注意：define 只在 build 生效，dev 由下面的 appVersionDefine 兜底。
  define: {
    __APP_VERSION__: JSON.stringify(pkg.version),
  },
  plugins: [
    react(),
    appVersionDefine(pkg.version),
    // worker 由 monaco-languageclient 的默认工厂用 import.meta.url 创建，
    // 不再用 vite-plugin-monaco-editor 注入 MonacoEnvironment（会和 codingame 的 worker 工厂冲突）
    codeInspectorPlugin({
      toggleButtonPos: "bottom-right",
    }),
    codeInspectorAbsolutePath(),
    rawExtHostIframe(),
    codingameSubpathResolver(),
  ],
  worker: {
    // monaco-languageclient 的 worker 由 import.meta.url 引用，内部还有动态导入，
    // 必须打成 ES 模块（iife 不支持 code-splitting）。
    format: "es",
  },
  // antd 的 DatePicker（@rc-component/picker）是动态 import dayjs，Vite 静态扫描扫不到，
  // 显式预构建，避免 dev 模式报 "Could not resolve dayjs"。
  optimizeDeps: {
    include: ["dayjs"],
    rolldownOptions: {
      plugins: [codingameExtensionResources()],
    },
  },
  build: {
    // 说明：这里不手写 manualChunks 拆编辑器内核。
    // 试过把 @codingame/@monaco-editor/monaco-languageclient 单独成 chunk，
    // 结果 monaco-vendor 12.8MB + index 0.7MB，总量比不拆还大（跨 chunk 的共享模块被复制），
    // 而 monaco 又是首屏必需的，拆了也省不下首屏。真正有效的瘦身是 App.tsx 里的路由级 lazy。
    rolldownOptions: {
      output: {},
    },
  },
  server: {
    host: "0.0.0.0",
    port: 5174,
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
