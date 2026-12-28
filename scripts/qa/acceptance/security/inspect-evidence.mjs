// Read-only QA utility: verify raw HTTP evidence does not retain bearer tokens
// or other obvious secrets, and summarize what was recorded.
// Usage: node scripts/qa/acceptance/security/inspect-evidence.mjs
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const rawDir = path.resolve(here, "../../../../docs/qa/acceptance-2026-12-24/security/raw");

function audit(name) {
  const file = path.join(rawDir, name);
  if (!fs.existsSync(file)) {
    console.log(`${name}: MISSING`);
    return;
  }
  const text = fs.readFileSync(file, "utf8");
  const lines = text.split(/\r?\n/).filter(Boolean).map((l) => JSON.parse(l));
  const headerKeys = new Set();
  for (const e of lines) for (const k of Object.keys(e.reqHeaders || {})) headerKeys.add(k);
  const tokenLike = text.match(/"token"\s*:\s*"[^"]{20,}"/g) || [];
  const authBearer = lines.filter((e) => e.auth === "bearer").length;
  console.log(JSON.stringify({
    file: name, records: lines.length, authBearer, reqHeaderKeys: [...headerKeys],
    longLiteralTokenValues: tokenLike.length,
    reqHeadersAlwaysEmpty: lines.every((e) => !e.reqHeaders || Object.keys(e.reqHeaders).length === 0),
  }));
  // show any recorded token-bearing response body (not requests) for review only
  const tokenResp = lines.filter((e) => /"token"\s*:\s*"/.test(e.respBody || "")).map((e) => e.seq);
  console.log("seqs whose RESPONSE carries a token (expected: login/unlock):", tokenResp.join(","));
}

audit("http-evidence.jsonl");
audit("http-cleanup.jsonl");
