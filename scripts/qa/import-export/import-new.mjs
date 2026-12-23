// 使用（与页面向导相同的）新解析/归一化逻辑：把 5 种导出文件导入空的目标表，再与源表逐行比对。
// 用法：node scripts/qa/import-export/import-new.mjs [mysql|postgres] [csv,json,xml,sql,xlsx]
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import {
  TARGETS, OUT_DIR, dbExec, dbColumns, dbInsert, dbPage,
} from "./live.mjs";
import { canonicalPage, clearSink, compare } from "./baseline-current.mjs";

const dataImport = await import(
  pathToFileURL(path.resolve("frontend/src/pages/SqlWorkbench/dataImport.ts")).href
);
const FORMATS = ["csv", "json", "xml", "sql", "xlsx"];

const dbTypeOf = (t) => (t.kind === "postgres" ? "postgresql" : t.kind);
const readText = (p) => new TextDecoder("utf-8").decode(fs.readFileSync(p));

export async function importWithNew(t, format) {
  const dbType = dbTypeOf(t);
  const base = path.join(OUT_DIR, t.kind, "ie_people");
  if (format === "sql") {
    // SQL 文件里的表名是导出时的源表：测试时把表名改成空的目标表（真实使用中导回同名空表即可）。
    const from = t.kind === "mysql"
      ? `\`${t.schema}\`.\`${t.source}\``
      : `"${t.schema}"."${t.source}"`;
    const to = t.kind === "mysql"
      ? `\`${t.schema}\`.\`${t.sink}\``
      : `"${t.schema}"."${t.sink}"`;
    const text = readText(base + ".sql").split(from).join(to);
    const stmts = dataImport.splitSqlStatements(text, dbType);
    if (stmts.length === 0) throw new Error("文件中没有可执行的 SQL 语句");
    for (const stmt of stmts) await dbExec(t, stmt);
    return { n: stmts.length, plan: null, parsed: stmts.length };
  }
  const cols = await dbColumns(t, t.schema, t.sink);
  const fileBuffer = fs.readFileSync(base + ".xlsx");
  const parsed =
    format === "csv" ? dataImport.parseCsv(readText(base + ".csv")) :
    format === "json" ? dataImport.parseJsonRows(readText(base + ".json")) :
    format === "xml" ? dataImport.parseXmlRows(readText(base + ".xml")) :
    await dataImport.readExcelRows(fileBuffer.buffer.slice(fileBuffer.byteOffset, fileBuffer.byteOffset + fileBuffer.byteLength));
  if (!parsed.headers.length) throw new Error("文件内容为空");
  if (!parsed.rows.length) throw new Error("文件中没有数据行");
  const plan = dataImport.buildImportPlan(cols, parsed.headers);
  if (!plan.columns.length) throw new Error("文件表头与目标表的列名不匹配");
  const names = plan.columns.map((m) => m.column.name);
  let n = 0;
  for (let i = 0; i < parsed.rows.length; i++) {
    const row = parsed.rows[i];
    const values = plan.columns.map((m) => dataImport.coerceImportValue(row[m.fileIndex], m.column, dbType));
    try {
      await dbInsert(t, t.schema, t.sink, names, values);
      n++;
    } catch (e) {
      throw new Error(`第 ${i + 2} 行导入失败：${e.message}`);
    }
  }
  return { n, plan, parsed: parsed.rows.length };
}

export async function runNew(t, formats = FORMATS) {
  for (const f of formats) {
    await clearSink(t);
    let line = "";
    try {
      const r = await importWithNew(t, f);
      await new Promise((res) => setTimeout(res, 100));
      const cmp = await compare(t);
      const info = r.plan
        ? ` mapped=${r.plan.columns.length} missing=[${r.plan.missingColumns.join(",")}] ignored=[${r.plan.ignoredHeaders.join(",")}] skipped=[${r.plan.skippedColumns.join(",")}]`
        : "";
      line = `n=${r.n} equal=${cmp.same} sink=${cmp.sinkCount}/${cmp.srcCount}${info}`;
      if (!cmp.same) {
        const firstSrc = cmp.src.find((x, i) => x !== cmp.sink[i]);
        const firstSink = cmp.sink.find((x, i) => x !== cmp.src[i]);
        line += `\n     first source: ${(firstSrc ?? "(none)").slice(0, 500)}`;
        line += `\n     first sink:   ${(firstSink ?? "(none)").slice(0, 500)}`;
      }
    } catch (e) {
      line = `ERROR: ${String(e.message ?? e).slice(0, 800)}`;
    }
    console.log(`[new import] ${t.kind} ${f}: ${line}`);
  }
}

const isMain = process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain) {
  const kinds = process.argv[2] && process.argv[2] !== "all" ? [process.argv[2]] : TARGETS.map((t) => t.kind);
  const formats = process.argv[3] ? process.argv[3].split(",") : FORMATS;
  for (const t of TARGETS) {
    if (!kinds.includes(t.kind)) continue;
    await runNew(t, formats);
  }
}
