// Generate docs/qa/acceptance-2026-12-24/security/case-matrix.md from raw/results-main.json.
// Usage: node scripts/qa/acceptance/security/gen-case-matrix.mjs
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "../../../..");
const sec = path.join(root, "docs/qa/acceptance-2026-12-24/security");
const r = JSON.parse(fs.readFileSync(path.join(sec, "raw/results-main.json"), "utf8"));

const byCat = new Map();
for (const c of r.cases) {
  if (!byCat.has(c.category)) byCat.set(c.category, []);
  byCat.get(c.category).push(c);
}

function esc(s) { return String(s).replaceAll("|", "\\|").replace(/\n/g, " "); }
function seqOf(c) {
  const e = c.evidenceSeq;
  if (Array.isArray(e)) return e.join(", ");
  if (e === undefined || e === null) return "";
  return String(e);
}

let out = [];
out.push("# 安全与 cluster 模式验收 — 用例矩阵");
out.push("");
out.push(`- runId: \`${r.runId}\``);
out.push(`- 目标: \`${r.target}\``);
out.push(`- 开始: ${r.startedAt}`);
out.push(`- 结束: ${r.finishedAt}`);
out.push(`- 总计 **${r.total}** / 通过 **${r.passed}** / 失败 **${r.failed}** / fatal: ${r.fatal}`);
out.push("- `seq` 对应 `raw/http-evidence.jsonl` 的同名序号（每条为一次实际 HTTP 请求/响应）；完整 detail 见 `raw/results-main.json`。");
out.push("- 分类汇总：");
out.push("");
out.push("| 分类 | 总数 | 通过 | 失败 |");
out.push("|---|---:|---:|---:|");
for (const [cat, cs] of byCat) {
  const p = cs.filter((c) => c.status === "pass").length;
  out.push(`| ${cat} | ${cs.length} | ${p} | ${cs.length - p} |`);
}
out.push("");
for (const [cat, cs] of byCat) {
  const p = cs.filter((c) => c.status === "pass").length;
  out.push(`## ${cat} — ${p}/${cs.length} passed`);
  out.push("");
  out.push("| ID | 结果 | 检查项 | seq |");
  out.push("|---|---|---|---|");
  for (const c of cs) {
    out.push(`| ${c.id} | ${c.status === "pass" ? "PASS" : "**FAIL**"} | ${esc(c.title)} | ${seqOf(c)} |`);
  }
  out.push("");
}
out.push("## 失败用例 detail");
out.push("");
for (const c of r.cases.filter((c) => c.status !== "pass")) {
  out.push(`### ${c.id} — ${c.title}`);
  out.push("");
  out.push("```json");
  out.push(JSON.stringify(c.detail, null, 2));
  out.push("```");
  out.push("");
}
fs.writeFileSync(path.join(sec, "case-matrix.md"), out.join("\n") + "\n");
console.log("wrote case-matrix.md, cases=" + r.cases.length);
