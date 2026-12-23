const XLSX = require(require("node:path").resolve("frontend/node_modules/xlsx"));
const fs = require("node:fs");
const b = fs.readFileSync("scripts/qa/import-export/artifacts/mysql/ie_people.xlsx");
const wb = XLSX.read(b, { cellDates: true });
const ws = wb.Sheets[wb.SheetNames[0]];
const cell = ws.B6;
console.log("B6.w", JSON.stringify(cell.w), "B6.v", JSON.stringify(cell.v), "t", cell.t);
const aoa = XLSX.utils.sheet_to_json(ws, { header: 1, raw: true, defval: null, blankrows: false });
console.log("row5[1]", JSON.stringify(aoa[5][1]));
const wb2 = XLSX.read(b, { cellDates: true, raw: true });
console.log("raw B6", JSON.stringify(wb2.Sheets[wb2.SheetNames[0]].B6.v));
const wb3 = XLSX.read(b, { cellDates: true, cellNF: true, dense: false });
console.log("default B6", JSON.stringify(wb3.Sheets[wb3.SheetNames[0]].B6.v));
const ws2 = XLSX.utils.aoa_to_sheet([["h"], ["line1\r\nline2"]]);
const out = XLSX.write({SheetNames:["s"],Sheets:{s:ws2}}, {type:"buffer", bookType:"xlsx"});
const wb4 = XLSX.read(out, {cellDates:true});
console.log("roundtrip v:", JSON.stringify(wb4.Sheets.s.A2.v));

