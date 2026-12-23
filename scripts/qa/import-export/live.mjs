// 数据导入/导出实库 QA：在 MySQL / PostgreSQL 上建表、灌种子、导出 → 清空/换表 → 导入 → 对比。
// 用法：node scripts/qa/import-export/live.mjs [setup|export|import|compare|all]
// 连接 id 取自环境变量 QA_MYSQL_ID / QA_PG_ID（默认值是本机开发环境的 id）。
import path from "node:path";
import fs from "node:fs";
import { pathToFileURL } from "node:url";

export const API = process.env.QA_API ?? "http://127.0.0.1:18000/api";
export const DB = process.env.QA_DB ?? "omni_ie_test";
export const OUT_DIR = path.resolve("scripts/qa/import-export/artifacts");

export const TARGETS = [
  {
    kind: "mysql",
    id: process.env.QA_MYSQL_ID ?? "25b1a3371df6b96c40b29afffdd89c4b",
    schema: DB,
    source: "ie_people",
    sink: "ie_people_imported",
  },
  {
    kind: "postgres",
    id: process.env.QA_PG_ID ?? "bc4515bed4bf6c3993a1b987ba39f403",
    schema: "public",
    source: "ie_people",
    sink: "ie_people_imported",
    database: DB,
  },
];

export async function request(url, init) {
  const r = await fetch(url, init);
  const text = await r.text();
  if (!r.ok) throw new Error(`${r.status} ${url}: ${text}`);
  return text ? JSON.parse(text) : null;
}

const q = encodeURIComponent;

/** 调 database API：自动带 database/schema 查询参数（浏览器里由拦截器补，脚本里必须显式带上）。 */
export async function dbGet(t, pathname, params = {}) {
  const sp = new URLSearchParams();
  if (t.database) sp.set("database", t.database);
  if (t.schema) sp.set("schema", t.schema);
  for (const [k, v] of Object.entries(params)) sp.set(k, String(v));
  return request(`${API}/database/${t.id}/${pathname}?${sp}`);
}

export async function dbExec(t, sql) {
  return request(`${API}/database/${t.id}/exec?database=${q(t.database ?? DB)}&schema=${q(t.schema)}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ sql, database: t.database ?? DB }),
  });
}

export async function dbQuery(t, sql) {
  return request(`${API}/database/${t.id}/query?database=${q(t.database ?? DB)}&schema=${q(t.schema)}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ sql, limit: 5000, database: t.database ?? DB }),
  });
}

export async function dbInsert(t, schema, table, columns, values) {
  return request(`${API}/database/${t.id}/table/insert?database=${q(t.database ?? DB)}&schema=${q(schema)}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ schema, table, columns, values }),
  });
}

export async function dbPage(t, schema, table, limit = 1000) {
  return dbGet(t, "table/data", { schema, table, offset: 0, limit });
}

export async function dbColumns(t, schema, table) {
  return dbGet(t, "columns", { schema, table });
}

/** 与库中真实数据一致、专门挑刺的种子行（JSON 可表示）。 */
export const SEED = [
  {
    name: "O'Brien, \"Jr.\"",
    age: 30,
    score: "1234.50",
    active: true,
    note: "第一行\n第二行, \"带引号\" & <tag>",
    created_at: "2026-01-02 03:04:05.123",
    payload: JSON.stringify({ tags: ["a", "b"], ok: true }),
  },
  {
    name: "李雷 😀",
    age: null,
    score: null,
    active: false,
    note: "emoji 😀 与 emoji ❤️",
    created_at: null,
    payload: null,
  },
  {
    name: null,
    age: 0,
    score: "0.00",
    active: true,
    note: "",
    created_at: "1999-12-31 23:59:59",
    payload: JSON.stringify({ 中文: "值" }),
  },
  {
    name: "  padded  ",
    age: -1,
    score: "-0.01",
    active: false,
    note: "back\\slash, semi; -- not comment /* nope */",
    created_at: "2024-02-29 12:00:00",
    payload: JSON.stringify({ arr: [1, null, 2] }),
  },
  {
    name: "line1\r\nline2",
    age: 7,
    score: "3.14",
    active: true,
    note: "tab\there",
    created_at: "2026-12-22 14:00:00.001",
    payload: "null",
  },
  {
    name: "NULL",
    age: null,
    score: null,
    active: null,
    note: null,
    created_at: null,
    payload: null,
  },
  {
    name: "\"quoted\"",
    age: 42,
    score: "9999999999999999.99",
    active: null,
    note: "end",
    created_at: "2000-01-01 00:00:00",
    payload: JSON.stringify([1, "two", { three: 3 }]),
  },
  {
    name: "semi;colon",
    age: 1,
    score: "0.10",
    active: false,
    note: "line1\nline2\nline3",
    created_at: "2026-06-01 08:00:00",
    payload: JSON.stringify({ quote: "he said \"hi\"" }),
  },
];

export function mysqlDDL(table, { drop = true } = {}) {
  return [
    ...(drop ? [`DROP TABLE IF EXISTS \`${table}\``] : []),
    `CREATE TABLE \`${table}\` (
      \`id\` INT NOT NULL AUTO_INCREMENT PRIMARY KEY,
      \`name\` VARCHAR(191),
      \`age\` INT,
      \`score\` DECIMAL(20,2),
      \`active\` TINYINT(1),
      \`note\` TEXT,
      \`created_at\` DATETIME(3),
      \`payload\` JSON
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
  ];
}

export function pgDDL(table, { drop = true } = {}) {
  return [
    ...(drop ? [`DROP TABLE IF EXISTS public."${table}"`] : []),
    `CREATE TABLE public."${table}" (
      "id" serial PRIMARY KEY,
      "name" varchar(191),
      "age" integer,
      "score" numeric(20,2),
      "active" boolean,
      "note" text,
      "created_at" timestamp(3),
      "payload" jsonb
    )`,
  ];
}

const hex = (s) => Buffer.from(s, "utf8").toString("hex");

export function seedSql(t, table) {
  const text = (s) =>
    t.kind === "mysql"
      ? `CONVERT(X'${hex(s)}' USING utf8mb4)`
      : `convert_from(decode('${hex(s)}','hex'),'UTF8')`;
  const json = (s) => (t.kind === "mysql" ? text(s) : `${text(s)}::jsonb`);
  const bool = (v) => (t.kind === "mysql" ? (v ? "1" : "0") : v ? "TRUE" : "FALSE");
  const rows = SEED.map((r) => {
    const cells = [
      r.name == null ? "NULL" : text(r.name),
      r.age == null ? "NULL" : String(r.age),
      r.score == null ? "NULL" : r.score,
      r.active == null ? "NULL" : bool(r.active),
      r.note == null ? "NULL" : text(r.note),
      r.created_at == null ? "NULL" : `'${r.created_at}'`,
      r.payload == null ? "NULL" : json(r.payload),
    ];
    return `(${cells.join(", ")})`;
  });
  const cols = t.kind === "mysql"
    ? "(`name`,`age`,`score`,`active`,`note`,`created_at`,`payload`)"
    : '("name","age","score","active","note","created_at","payload")';
  return `INSERT INTO ${t.kind === "mysql" ? `\`${table}\`` : `public."${table}"`} ${cols} VALUES\n${rows.join(",\n")}`;
}

export async function setup() {
  fs.mkdirSync(OUT_DIR, { recursive: true });
  for (const t of TARGETS) {
    for (const table of [t.source, t.sink]) {
      const stmts = t.kind === "mysql" ? mysqlDDL(table) : pgDDL(table);
      for (const s of stmts) await dbExec(t, s);
    }
    await dbExec(t, seedSql(t, t.source));
    const cnt = await dbQuery(t, `SELECT COUNT(*) AS c FROM ${t.kind === "mysql" ? `\`${t.source}\`` : `"${t.source}"`}`);
    console.log(`[setup] ${t.kind}: source seeded →`, JSON.stringify(cnt.rows ?? cnt));
    // 也让 sink 有等价结构与种子，先用它做“导入前”的基线
    await dbExec(t, seedSql(t, t.sink));
  }
}

/** 以 ExportFormat 的页面数据结构（columns/rows）读取源表，先去掉 id 自增列（导出时用户会导整表含 id）。 */
export async function readPage(t, table) {
  const page = await dbPage(t, t.schema, table, 1000);
  return page;
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  const cmd = process.argv[2] ?? "setup";
  if (cmd === "setup") await setup();
  else console.log("unknown command", cmd);
}
