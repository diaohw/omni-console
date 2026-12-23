// 用真实的 exportRows() 生成 5 种格式的导出文件（含 BOM），落盘到 artifacts/<kind>/。
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { TARGETS, OUT_DIR, readPage } from "./live.mjs";

const exportMod = await import(
  pathToFileURL(path.resolve("frontend/src/pages/SqlWorkbench/exportFormats.ts")).href
);

export async function captureExports(t, page) {
  const dir = path.join(OUT_DIR, t.kind);
  fs.mkdirSync(dir, { recursive: true });
  const cols = page.columns.map((c) => c.name);
  const formats = ["csv", "json", "xml", "sql", "xlsx"];
  const blobs = new Map();
  const origURL = URL.createObjectURL;
  const origRevoke = URL.revokeObjectURL;
  const origDoc = globalThis.document;
  const origCwd = process.cwd();
  URL.createObjectURL = (blob) => {
    const token = `blob:qa/${blobs.size}`;
    blobs.set(token, blob);
    return token;
  };
  URL.revokeObjectURL = () => {};
  const stubDocument = {
    createElement: () => ({
      click() {
        // 由 downloadFile 设置的 href/download 读取
        const dest = path.join(dir, this.download.replace(/^table_/, ""));
        blobs.get(this.href).arrayBuffer().then((buf) => fs.writeFileSync(dest, Buffer.from(buf)));
      },
      href: "",
      download: "",
    }),
    body: { appendChild() {}, removeChild() {} },
  };
  globalThis.document = stubDocument;
  const dbType = t.kind === "postgres" ? "postgresql" : t.kind;
  const columnTypes = page.columns.map((c) => c.dataType);
  for (const f of formats) {
    const dest = path.join(dir, `ie_people.${f === "xlsx" ? "xlsx" : f}`);
    try { fs.rmSync(dest, { force: true }); } catch {}
    process.chdir(dir);
    await exportMod.exportRows("ie_people", cols, page.rows, f, {
      dbType,
      schema: t.schema,
      columnTypes,
    });
    await new Promise((r) => setTimeout(r, 50));
    const exists = fs.existsSync(dest);
    console.log(`[export] ${t.kind} ${f}: ${exists ? fs.statSync(dest).size + " bytes" : "NO FILE"}`);
  }
  process.chdir(origCwd);
  URL.createObjectURL = origURL;
  URL.revokeObjectURL = origRevoke;
  globalThis.document = origDoc;
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  for (const t of TARGETS) {
    const page = await readPage(t, t.source);
    await captureExports(t, page);
  }
}
