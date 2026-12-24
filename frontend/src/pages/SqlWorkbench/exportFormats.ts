/** 表格数据的取值/转义工具：数据页、SQL 编辑器与导入/导出向导共用。
 *
 * 注意：CSV / Excel / JSON / XML / HTML / SQL 的「文件生成」已经全部移到引擎侧
 * （`POST /api/database/{id}/export/data`，游标逐行边读边写），前端不再拼整份文件，
 * 这里只保留单元格级的格式化与字面量工具。
 */

export function formatDisplay(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

export function isNumericType(dataType: string): boolean {
  return /int|float|double|decimal|numeric|real|bigint|smallint|tinyint|number/i.test(
    dataType
  );
}

export function parseValue(v: string): unknown {
  if (v === "" || v.toLowerCase() === "null") return null;
  return v;
}

/**
 * CSV 单元格序列化。与 dataImport.parseCsv 的约定互逆：
 * - NULL 写成不带引号的 NULL
 * - 空字符串、字面量 "NULL"、首尾有空白的文本加引号，避免读回时被误认成 null
 * - 含逗号 / 双引号 / 换行 / 回车的文本按 RFC 4180 加引号并双写引号
 */
export function csvField(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  let s: string;
  if (typeof v === "object") s = JSON.stringify(v) ?? "";
  else s = String(v);
  const ambiguous =
    s === "" || s.toLowerCase() === "null" || /^\s/.test(s) || /\s$/.test(s);
  if (ambiguous || /[",\r\n]/.test(s)) {
    return '"' + s.replace(/"/g, '""') + '"';
  }
  return s;
}

/** 兼容旧名：导出 CSV 的单元格序列化。 */
export const csvCell = csvField;

function isBacktickDialect(dbType?: string): boolean {
  return dbType === "mysql" || dbType === "clickhouse";
}

/** 按方言引用标识符：MySQL / ClickHouse 用反引号，PG / 达梦 用双引号。 */
export function quoteIdent(name: string, dbType?: string): string {
  if (isBacktickDialect(dbType)) return "`" + name.replace(/`/g, "``") + "`";
  return '"' + name.replace(/"/g, '""') + '"';
}

/** MySQL / ClickHouse 字符串字面量转义（反斜杠是转义符）。 */
function mysqlStringBody(s: string): string {
  return s
    .replace(/\\/g, "\\\\")
    .replace(/'/g, "''")
    .replace(/\n/g, "\\n")
    .replace(/\r/g, "\\r")
    .replace(/\t/g, "\\t")
    .replace(/\0/g, "\\0")
    .replace(/\x1a/g, "\\Z");
}

/**
 * SQL 字面量。dbType 决定字符串转义和时间的写法。
 * columnType 可选：MySQL 的 DATETIME 不接受导出的 RFC3339（带 T/Z）文本，
 * 拿到列类型后把它归一成 "YYYY-MM-DD HH:mm:ss[.fff]"。
 */
export function sqlVal(v: unknown, dbType?: string, columnType = ""): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "number") return Number.isFinite(v) ? String(v) : "NULL";
  if (typeof v === "boolean") return v ? "TRUE" : "FALSE";
  if (Array.isArray(v)) {
    // ClickHouse 的 Array/Tuple 值导出为数组字面量；其它方言仍按 JSON 文本处理
    if (dbType === "clickhouse") {
      return "[" + v.map((x) => sqlVal(x, dbType)).join(", ") + "]";
    }
    const s = JSON.stringify(v) ?? "";
    if (isBacktickDialect(dbType)) return "'" + mysqlStringBody(s) + "'";
    return "'" + s.replace(/'/g, "''") + "'";
  }
  if (v instanceof Date) {
    if (isNaN(v.getTime())) return "NULL";
    const s = v.toISOString().replace("T", " ").replace(/\.\d+Z$|Z$/, "");
    return "'" + s + "'";
  }
  if (typeof v === "object" && dbType === "clickhouse") {
    // ClickHouse Map / Tuple 字面量：{'k': v}
    const entries = Object.entries(v as Record<string, unknown>)
      .map(([k, val]) => `${sqlVal(k, dbType)}: ${sqlVal(val, dbType)}`)
      .join(", ");
    return `{${entries}}`;
  }
  let s: string;
  if (typeof v === "object") s = JSON.stringify(v) ?? "";
  else s = String(v);

  if (columnType) {
    const t = columnType.toLowerCase();
    if (/timestamp|datetime/.test(t)) {
      const withZone = /with time zone|timestamptz/.test(t);
      if (!withZone) {
        const m = /^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2})(?:\.(\d+))?(?:Z|[+-]\d{2}:?\d{2})?$/.exec(
          s.trim()
        );
        if (m) s = `${m[1]} ${m[2]}${m[3] ? "." + m[3] : ""}`;
      }
    } else if (t === "date") {
      const m = /^(\d{4}-\d{2}-\d{2})/.exec(s.trim());
      if (m) s = m[1];
    }
  }

  if (isBacktickDialect(dbType)) return "'" + mysqlStringBody(s) + "'";
  return "'" + s.replace(/'/g, "''") + "'";
}

/** 直接保存二进制 Blob（库级 .sql 转储等后端生成的内容用，不再加 BOM）。 */
export function saveBlob(filename: string, blob: Blob) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

export type ExportFormat = "csv" | "json" | "xml" | "html" | "sql" | "xlsx";

/** 复制格式：结果表格与表数据表格共用。 */
export type CopyFormat = "tsv" | "csv" | "json" | "markdown" | "sqlInsert" | "sqlUpdate";

export interface CopyColumn {
  name: string;
  dataType?: string;
  primaryKey?: boolean;
}

function copyTextValue(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

/** 行集复制为 TSV/CSV/JSON/Markdown 文本。 */
export function rowsToCopyText(
  columns: CopyColumn[],
  rows: unknown[][],
  format: CopyFormat,
  opts?: { dbType?: string; schema?: string; table?: string }
): string {
  if (format === "json") {
    const objs = rows.map((r) => {
      const o: Record<string, unknown> = {};
      columns.forEach((c, i) => {
        o[c.name] = r[i];
      });
      return o;
    });
    return JSON.stringify(objs, null, 2);
  }
  if (format === "markdown") {
    const esc = (v: unknown) => copyTextValue(v).replace(/\|/g, "\\|").replace(/\r?\n/g, "<br>");
    const head = "| " + columns.map((c) => c.name.replace(/\|/g, "\\|")).join(" | ") + " |";
    const sep = "| " + columns.map(() => "---").join(" | ") + " |";
    const body = rows.map((r) => "| " + r.map(esc).join(" | ") + " |");
    return [head, sep, ...body].join("\n");
  }
  if (format === "sqlInsert") {
    if (!opts?.table) return "";
    const qi = (n: string) => quoteIdent(n, opts.dbType);
    const target = opts.schema ? `${qi(opts.schema)}.${qi(opts.table)}` : qi(opts.table);
    const cols = columns.map((c) => qi(c.name)).join(", ");
    return rows
      .map(
        (r) =>
          `INSERT INTO ${target} (${cols}) VALUES (${r
            .map((v, i) => sqlVal(v, opts.dbType, columns[i]?.dataType ?? ""))
            .join(", ")});`
      )
      .join("\n");
  }
  if (format === "sqlUpdate") {
    if (!opts?.table) return "";
    const pkCols = columns.filter((c) => c.primaryKey);
    if (pkCols.length === 0) return "";
    const qi = (n: string) => quoteIdent(n, opts.dbType);
    const target = opts.schema ? `${qi(opts.schema)}.${qi(opts.table)}` : qi(opts.table);
    return rows
      .map((r) => {
        const sets: string[] = [];
        const wheres: string[] = [];
        columns.forEach((c, i) => {
          const val = sqlVal(r[i], opts.dbType, c.dataType ?? "");
          if (c.primaryKey) wheres.push(`${qi(c.name)} = ${val}`);
          else sets.push(`${qi(c.name)} = ${val}`);
        });
        if (sets.length === 0 || wheres.length === 0) return "";
        return `UPDATE ${target} SET ${sets.join(", ")} WHERE ${wheres.join(" AND ")};`;
      })
      .filter(Boolean)
      .join("\n");
  }
  const delim = format === "tsv" ? "\t" : ",";
  const cell = (v: unknown) => {
    if (format === "csv") return csvField(v);
    return copyTextValue(v).replace(/[\t\r\n]+/g, " ");
  };
  const head = columns.map((c) => cell(c.name)).join(delim);
  const body = rows.map((r) => r.map(cell).join(delim));
  return [head, ...body].join("\n");
}
