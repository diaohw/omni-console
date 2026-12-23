import fs from "node:fs";
import { pathToFileURL } from "node:url";

const m = await import(pathToFileURL("frontend/src/pages/SqlWorkbench/dataImport.ts").href);
const p = m.parseCsv(fs.readFileSync("scripts/qa/import-export/artifacts/mysql/ie_people.csv", "utf8"));
console.log(JSON.stringify(p.headers));
console.log(JSON.stringify(p.rows[7]));
const q = m.parseJsonRows(fs.readFileSync("scripts/qa/import-export/artifacts/mysql/ie_people.json", "utf8"));
console.log(JSON.stringify(q.rows[7]));
const x = m.parseXmlRows(fs.readFileSync("scripts/qa/import-export/artifacts/mysql/ie_people.xml", "utf8"));
console.log(JSON.stringify(x.rows[7]));
const s = fs.readFileSync("scripts/qa/import-export/artifacts/mysql/ie_people.sql", "utf8");
console.log("SQL head:", JSON.stringify(s.split("\n")[0].slice(0, 160)));
const sp = fs.readFileSync("scripts/qa/import-export/artifacts/postgres/ie_people.sql", "utf8");
console.log("PG SQL head:", JSON.stringify(sp.split("\n")[0].slice(0, 160)));
