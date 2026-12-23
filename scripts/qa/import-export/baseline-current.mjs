// 用「当前 ImportExportWizard.tsx 里的导入逻辑」逐格式对 sink 表执行导入，记录失败/成功和差异。
// 这是为了留证：修复前基线。修复后应改用 import 模块。
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import {
  TARGETS, OUT_DIR, dbExec, dbColumns, dbInsert, dbPage, request, API,
} from "./live.mjs";

const FORMATS = ["csv", "json", "xml", "sql", "xlsx"];
const XLSX = await import(pathToFileURL(path.resolve("frontend/node_modules/xlsx/xlsx.mjs")).href);

export function parseValue(v) {
  if (v === "" || v.toLowerCase() === "null") return null;
  return v;
}

/** 模拟浏览器 File.text()：UTF-8 解码并按规范吞掉 BOM。 */
export function readLikeFile(p) {
  return new TextDecoder("utf-8").decode(fs.readFileSync(p));
}

export async function clearSink(t) {
  if (t.kind === "mysql") await dbExec(t, `TRUNCATE TABLE \`${t.sink}\``);
  else await dbExec(t, `TRUNCATE TABLE public."${t.sink}" RESTART IDENTITY`);
}

export async function currentImport(t, format) {
  // 完全照抄 ImportExportWizard.doImport 的当前实现
  const cols = (await dbColumns(t, t.schema, t.sink)).filter((c) => !c.primaryKey).map((c) => c.name);
  const base = path.join(OUT_DIR, t.kind, "ie_people");
  let n = 0;
  if (format === "sql") {
    const statements = readLikeFile(base + ".sql").split(/;\s*(?:\r?\n|$)/).map((s) => s.trim()).filter(Boolean);
    for (const stmt of statements) await dbExec(t, stmt); // execDatabase(connId, stmt) 只有拦截器补 database
    n = statements.length;
  } else if (format === "xlsx") {
    const wb = XLSX.read(fs.readFileSync(base + ".xlsx"));
    const ws = wb.Sheets[wb.SheetNames[0]];
    const rows = XLSX.utils.sheet_to_json(ws, { header: 1 });
    if (rows.length < 2) throw new Error("文件内容为空");
    const header = rows[0].map((h) => String(h ?? ""));
    const map = cols.map((c) => header.indexOf(c));
    for (const r of rows.slice(1)) {
      const values = map.map((i) => (i >= 0 ? parseValue(String(r[i] ?? "")) : null));
      await dbInsert(t, t.schema, t.sink, cols, values);
      n += 1;
    }
  } else if (format === "json") {
    const parsed = JSON.parse(readLikeFile(base + ".json"));
    for (const obj of parsed) {
      const values = cols.map((c) => parseValue(String(obj[c] ?? "")));
      await dbInsert(t, t.schema, t.sink, cols, values);
      n += 1;
    }
  } else {
    // csv 和 xml 都落这里（xml 没有专门分支）
    const lines = readLikeFile(base + "." + format).split(/\r?\n/).filter(Boolean);
    if (lines.length < 2) throw new Error("CSV 内容为空");
    for (const line of lines.slice(1)) {
      const values = line.split(",").map((v) => parseValue(v.replace(/^"|"$/g, "")));
      await dbInsert(t, t.schema, t.sink, cols, values);
      n += 1;
    }
  }
  return n;
}

/** 规范化一行（去 id）：按 JSON 字符串稳定比较，跳过 JSON 列键序/空格差异。 */
export function canonicalPage(page) {
  const idIdx = page.columns.findIndex((c) => c.name === "id");
  const jsonIdx = page.columns.findIndex((c) => c.dataType === "json" || c.dataType === "jsonb");
  const jsonPos = jsonIdx - (jsonIdx > idIdx ? 1 : 0);
  return page.rows
    .map((r) => {
      const row = r.filter((_, i) => i !== idIdx);
      if (jsonPos >= 0 && typeof row[jsonPos] === "string") {
        try { row[jsonPos] = "@json:" + stable(JSON.parse(row[jsonPos])); } catch {}
      }
      return JSON.stringify(row);
    })
    .sort();
}

function stable(v) {
  if (Array.isArray(v)) return "[" + v.map(stable).join(",") + "]";
  if (v && typeof v === "object") return "{" + Object.keys(v).sort().map((k) => JSON.stringify(k) + ":" + stable(v[k])).join(",") + "}";
  return JSON.stringify(v);
}

export async function compare(t) {
  const a = await dbPage(t, t.schema, t.source, 1000);
  const b = await dbPage(t, t.schema, t.sink, 1000);
  const ca = canonicalPage(a), cb = canonicalPage(b);
  const same = ca.length === cb.length && ca.every((x, i) => x === cb[i]);
  return { same, srcCount: ca.length, sinkCount: cb.length, src: ca, sink: cb };
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  for (const t of TARGETS) {
    for (const f of FORMATS) {
      let result = "";
      await clearSink(t);
      try {
        const n = await currentImport(t, f);
        await new Promise((r) => setTimeout(r, 100));
        const cmp = await compare(t);
        const cnt = await dbPage(t, t.schema, t.sink, 1000);
        result = n + " rows attempted; sinkRows=" + cnt.rows.length + "; equal=" + cmp.same;
        if (!cmp.same) {
          const first = cmp.sink.find((x, i) => x !== cmp.src[i]);
          result += "\n     first diff sink=" + (first ?? "(missing)").slice(0, 300);
        }
      } catch (e) {
        result = "ERROR: " + String(e.message ?? e).slice(0, 500);
      }
      console.log(`[baseline import] ${t.kind} ${f}: ${result}`);
    }
  }
}
