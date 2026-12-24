#!/usr/bin/env node
/**
 * 版本号单一事实来源：仓库根目录的 VERSION 文件（纯文本，如 0.8.0）。
 *
 * 用法：
 *   node scripts/sync-version.mjs           把 VERSION 写到所有派生位置
 *   node scripts/sync-version.mjs --check   只检查是否一致，不一致退出码 1（CI / 提交前用）
 *
 * 派生位置：
 *   frontend/package.json                 —— vite 构建期注入 __APP_VERSION__（侧栏显示的就是它）
 *   frontend/package-lock.json            —— 根与 packages[""] 的 version
 *   desktop/src-tauri/tauri.conf.json     —— 安装包版本
 *   desktop/src-tauri/Cargo.toml          —— Rust crate 版本
 *   desktop/src-tauri/Cargo.lock          —— omni-console 这个 package 的 version
 *   engine/docs/openapi.yaml / .json      —— info.version
 *   README.md                             —— 反引号版本号（标题行与「项目状态」）
 *
 * 为什么用 VERSION 而不是某个 package.json：需要同时喂给 npm、Tauri、Cargo、
 * OpenAPI（YAML）和 Markdown 五种载体，纯文本文件是唯一都能直接读的形式。
 * 只做定点替换，不重排、不重新序列化，避免把整文件 diff 弄脏。
 */
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const checkOnly = process.argv.includes("--check");
const SEMVER = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;

function read(rel) {
  const abs = path.join(root, rel);
  return fs.existsSync(abs) ? fs.readFileSync(abs, "utf8") : null;
}

/** 只替换第一处匹配（正则不加 g），两个捕获组：前缀 + 后缀，中间填版本号 */
const one = (re) => (s, v) => s.replace(re, (m, a, b) => a + v + b);

const targets = [
  // 顶层 "version": "x"（package.json 里 version 在 name 之后、且是唯一顶层版本字段）
  { file: "frontend/package.json", apply: one(/("version"\s*:\s*")[^"]*(")/) },

  // package-lock.json：顶层一处 + packages[""] 一处，都紧跟在自家包 name 之后（用 /g 一次改完）
  {
    file: "frontend/package-lock.json",
    apply: (s, v) =>
      s.replace(
        /("name"\s*:\s*"omni-console-frontend",\s*"version"\s*:\s*")[^"]*(")/g,
        (m, a, b) => a + v + b
      ),
  },

  // 桌面壳的 npm 工程（Tauri CLI 所在），pretauri 钩子会先跑本脚本
  { file: "desktop/package.json", apply: one(/("version"\s*:\s*")[^"]*(")/) },
  {
    file: "desktop/package-lock.json",
    apply: (s, v) =>
      s.replace(
        /("name"\s*:\s*"omni-console-desktop",\s*"version"\s*:\s*")[^"]*(")/g,
        (m, a, b) => a + v + b
      ),
  },

  { file: "desktop/src-tauri/tauri.conf.json", apply: one(/("version"\s*:\s*")[^"]*(")/) },
  {
    file: "desktop/src-tauri/Cargo.toml",
    apply: (s, v) => s.replace(/^version\s*=\s*"[^"]*"/m, `version = "${v}"`),
  },

  {
    file: "desktop/src-tauri/Cargo.lock",
    apply: (s, v) =>
      s.replace(
        /(name\s*=\s*"omni-console"\r?\nversion\s*=\s*")[^"]*(")/,
        (m, a, b) => a + v + b
      ),
  },

  {
    file: "engine/docs/openapi.yaml",
    apply: (s, v) => s.replace(/^ {2}version:.*$/m, `  version: ${v}`),
  },
  { file: "engine/docs/openapi.json", apply: one(/("version"\s*:\s*")[^"]*(")/) },

  // README 里所有 `vX.Y.Z`
  {
    file: "README.md",
    apply: (s, v) =>
      s.replace(/`v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?`/g, () => `\`v${v}\``),
  },
];

function main() {
  const raw = read("VERSION");
  if (raw == null) {
    console.error("[version] 缺少 VERSION 文件（仓库根目录）");
    process.exit(2);
  }
  const version = raw.trim();
  if (!SEMVER.test(version)) {
    console.error(`[version] VERSION 内容不是合法语义化版本：${JSON.stringify(raw)}`);
    process.exit(2);
  }

  const drifted = [];
  for (const t of targets) {
    const before = read(t.file);
    if (before == null) {
      console.warn(`[version] 跳过不存在的文件：${t.file}`);
      continue;
    }
    const after = t.apply(before, version);
    if (after === before) continue;
    drifted.push(t.file);
    if (!checkOnly) fs.writeFileSync(path.join(root, t.file), after);
  }

  if (checkOnly) {
    if (drifted.length === 0) {
      console.log(`[version] 一致：${version}`);
      return;
    }
    console.error(`[version] 以下文件与 VERSION(${version}) 不一致：`);
    for (const f of drifted) console.error(`  - ${f}`);
    console.error("[version] 执行 node scripts/sync-version.mjs 修正（只需要改 VERSION）");
    process.exit(1);
  }

  if (drifted.length === 0) {
    console.log(`[version] 已是 ${version}，无需修改`);
  } else {
    console.log(`[version] 已同步到 ${version}：`);
    for (const f of drifted) console.log(`  - ${f}`);
  }
}

main();
