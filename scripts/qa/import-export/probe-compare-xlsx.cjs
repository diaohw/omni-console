const path = require("node:path");
const fs = require("node:fs");
const os = require("node:os");
const XLSX = require(path.resolve("frontend/node_modules/xlsx"));

const api = path.resolve("scripts/qa/import-export/artifacts/mysql/ie_people.xlsx");
const ui = path.join(os.homedir(), "Downloads", "table_ie_people.xlsx");

function readAoa(p) {
  const wb = XLSX.read(fs.readFileSync(p), { cellDates: true, raw: true });
  return XLSX.utils.sheet_to_json(wb.Sheets[wb.SheetNames[0]], {
    header: 1,
    raw: true,
    defval: null,
    blankrows: false,
  });
}

const a = readAoa(api);
const b = readAoa(ui);
const diffs = [];
for (let r = 0; r < Math.max(a.length, b.length); r++) {
  for (let c = 0; c < Math.max(a[r]?.length ?? 0, b[r]?.length ?? 0); c++) {
    const x = a[r]?.[c];
    const y = b[r]?.[c];
    if (JSON.stringify(x) !== JSON.stringify(y)) diffs.push({ r: r + 1, c: c + 1, api: x, ui: y });
  }
}
console.log(JSON.stringify({ apiRows: a.length, uiRows: b.length, diffCount: diffs.length, diffs }, null, 2));
