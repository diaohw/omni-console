// 跑一遍全部 API 级回环，把 UTF-8 输出留档（避免 PowerShell 重定向的 UTF-16LE）。
import fs from "node:fs";
import { TARGETS } from "./live.mjs";
import { runNew } from "./import-new.mjs";

const lines = [];
const originalLog = console.log;
console.log = (...args) => {
  lines.push(args.map(String).join(" "));
  originalLog(...args);
};
for (const t of TARGETS) await runNew(t, ["csv", "json", "xml", "sql", "xlsx"]);
fs.writeFileSync(new URL("./api-results.txt", import.meta.url), lines.join("\n") + "\n");
