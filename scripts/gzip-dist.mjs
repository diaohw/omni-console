#!/usr/bin/env node
// 把前端 dist 预压缩成「gz-only」目录，供 engine/internal/web 的 go:embed 嵌入。
//
// 背景：go:embed 是原样嵌入，不做任何压缩，19MB 的前端会让二进制直接胖 19MB。
// 这里在构建期把每个文本资源压成 .gz（体积降到约 1/3），运行时由 Handler 按
// Accept-Encoding 直接返回 gzip 字节，浏览器自行解压，服务端没有解压开销。
//
// 已经是压缩格式的图片/字体不重复压缩，原样保留；Handler 同时兼容两种形态。
//
// 用法：node scripts/gzip-dist.mjs <dist 目录> <输出目录>
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";

const [, , srcArg, outArg] = process.argv;
if (!srcArg || !outArg) {
  console.error("用法: node scripts/gzip-dist.mjs <dist 目录> <输出目录>");
  process.exit(1);
}

const src = path.resolve(srcArg);
const out = path.resolve(outArg);
if (!fs.existsSync(src)) {
  console.error(`[gzip-dist] 源目录不存在: ${src}`);
  process.exit(1);
}

// 这些格式本身已压缩，再 gzip 反而更大（woff2 内部是 brotli，png/jpg 是 DEFLATE），原样复制。
const ALREADY_COMPRESSED = new Set([".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".woff", ".woff2", ".zip", ".gz", ".br"]);

let files = 0;
let copied = 0;
let inBytes = 0;
let outBytes = 0;

function walk(dir, rel) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, ent.name);
    const relPath = rel ? path.join(rel, ent.name) : ent.name;
    if (ent.isDirectory()) {
      walk(abs, relPath);
      continue;
    }
    if (!ent.isFile()) continue;

    const buf = fs.readFileSync(abs);
    const ext = path.extname(ent.name).toLowerCase();
    inBytes += buf.length;

    if (ALREADY_COMPRESSED.has(ext)) {
      const dest = path.join(out, relPath);
      fs.mkdirSync(path.dirname(dest), { recursive: true });
      fs.writeFileSync(dest, buf);
      copied++;
      outBytes += buf.length;
      continue;
    }

    const gz = zlib.gzipSync(buf, { level: zlib.constants.Z_BEST_COMPRESSION });
    const dest = path.join(out, relPath + ".gz");
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.writeFileSync(dest, gz);
    files++;
    outBytes += gz.length;
  }
}

fs.rmSync(out, { recursive: true, force: true });
fs.mkdirSync(out, { recursive: true });
walk(src, "");

const mb = (n) => (n / 1048576).toFixed(2);
// 入口文件必须存在：Handler 的 SPA 回退依赖 index.html(.gz)
if (!fs.existsSync(path.join(out, "index.html.gz")) && !fs.existsSync(path.join(out, "index.html"))) {
  console.error("[gzip-dist] 输出目录里没有 index.html(.gz)，前端产物可能不完整");
  process.exit(1);
}
console.log(
  `[gzip-dist] 压缩 ${files} 个 / 原样 ${copied} 个：${mb(inBytes)} MB → ${mb(outBytes)} MB` +
    `（${((100 * outBytes) / inBytes).toFixed(1)}%）`,
);
