import fs from "node:fs";
const f = "scripts/qa/import-export/ui-results.jsonl";
const buf = fs.readFileSync(f);
let text;
try { text = buf.toString("utf8"); } catch {}
const parts = text.split(/\r?\n/).filter(Boolean);
for (const p of parts) {
  const norm = p.includes("\0") ? Buffer.from(p, "utf8").toString("utf16le") : p;
  console.log("LINE", JSON.stringify(norm).slice(0, 300));
}
