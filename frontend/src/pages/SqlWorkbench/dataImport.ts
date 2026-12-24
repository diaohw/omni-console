/**
 * 表数据导入的解析、列映射与值归一化（纯函数，无 UI 依赖，便于单测）。
 * 与 exportFormats.ts 的可逆格式（CSV / JSON / XML / SQL / XLSX）互为逆操作。
 */
export interface ImportColumnMeta {
  name: string;
  dataType: string;
  nullable?: boolean;
  primaryKey?: boolean;
  autoIncrement?: boolean;
  generated?: string;
}

export interface ParsedRows {
  headers: string[];
  rows: unknown[][];
}

/**
 * 一个「可导入的数据集」：多 sheet 的 Excel、多文件 zip、多表的 JSON/XML
 * 都会被拆成若干个数据集，每个数据集对应一张目标表。
 */
export interface ParsedDataset {
  /** 展示名：sheet 名 / zip 内文件名 / JSON key / XML 里的 table name */
  source: string;
  /** 建议目标表（清单里写明的表名，或从文件名推断），可能为空 */
  table: string;
  schema?: string;
  database?: string;
  rows: ParsedRows;
}

export function stripBom(text: string): string {
  return text.charCodeAt(0) === 0xfeff ? text.slice(1) : text;
}

/* ------------------------------------------------------------------ */
/* CSV                                                                */
/* ------------------------------------------------------------------ */

interface CsvCell {
  text: string;
  quoted: boolean;
}

/**
 * RFC 4180 风格的 CSV 解析：支持引号字段（含逗号 / 双引号 / 换行）、
 * 引号转义 ""、CRLF/LF/CR 换行和 UTF-8 BOM。
 *
 * 值与 null 的约定（与 csvField 的写出约定互逆）：
 * - 带引号的字段永远是字符串（包括 "" 和 "NULL"）
 * - 不带引号的空字段、不带引号的 NULL（大小写不敏感）是 null
 */
export function parseCsv(text: string): ParsedRows {
  const src = stripBom(text);
  const records: CsvCell[][] = [];
  let record: CsvCell[] = [];
  let field = "";
  let quoted = false;
  let inQuotes = false;
  let quoteClosed = false;
  let fieldStarted = false;

  const endField = () => {
    record.push({ text: field, quoted });
    field = "";
    quoted = false;
    quoteClosed = false;
    fieldStarted = false;
  };
  const endRecord = () => {
    endField();
    records.push(record);
    record = [];
  };

  let i = 0;
  while (i < src.length) {
    const ch = src[i];
    if (inQuotes) {
      if (ch === '"') {
        if (src[i + 1] === '"') {
          field += '"';
          i += 2;
          continue;
        }
        inQuotes = false;
        quoteClosed = true;
        i++;
        continue;
      }
      field += ch;
      i++;
      continue;
    }
    if (quoteClosed) {
      if (ch === ",") {
        endField();
        i++;
        continue;
      }
      if (ch === "\n" || ch === "\r") {
        if (ch === "\r" && src[i + 1] === "\n") i++;
        endRecord();
        i++;
        continue;
      }
      if (ch === " " || ch === "\t") {
        // 闭合引号与分隔符之间的空白是格式性的，忽略
        i++;
        continue;
      }
      // 引号后跟其它文本：宽容处理，当成普通文本
      field += ch;
      quoteClosed = false;
      i++;
      continue;
    }
    if (ch === '"' && !fieldStarted) {
      inQuotes = true;
      quoted = true;
      fieldStarted = true;
      i++;
      continue;
    }
    if (ch === ",") {
      endField();
      i++;
      continue;
    }
    if (ch === "\n" || ch === "\r") {
      if (ch === "\r" && src[i + 1] === "\n") i++;
      endRecord();
      i++;
      continue;
    }
    field += ch;
    fieldStarted = true;
    i++;
  }
  if (inQuotes) throw new Error("CSV 解析失败：存在未闭合的引号");
  if (fieldStarted || field.length > 0 || quoted || record.length > 0) endRecord();

  // 去掉完全空白的行（单个未加引号的空字段）
  const nonEmpty = records.filter(
    (r) => !(r.length === 1 && r[0].text === "" && !r[0].quoted)
  );
  if (nonEmpty.length === 0) return { headers: [], rows: [] };

  const headers = nonEmpty[0].map((c) => c.text);
  const rows = nonEmpty.slice(1).map((rec) =>
    headers.map((_, idx) => {
      const cell = rec[idx];
      if (!cell) return null;
      if (cell.quoted) return cell.text;
      if (cell.text === "" || cell.text.toLowerCase() === "null") return null;
      return cell.text;
    })
  );
  return { headers, rows };
}

/* ------------------------------------------------------------------ */
/* JSON                                                               */
/* ------------------------------------------------------------------ */

/** 解析对象数组 JSON。列顺序为所有对象键的首次出现顺序；缺失键按 null 处理。 */
export function parseJsonRows(text: string): ParsedRows {
  let data: unknown;
  try {
    data = JSON.parse(stripBom(text));
  } catch (e) {
    throw new Error("JSON 解析失败：" + (e instanceof Error ? e.message : String(e)));
  }
  if (!Array.isArray(data)) throw new Error("JSON 需为对象数组");
  if (data.length === 0) return { headers: [], rows: [] };

  const headers: string[] = [];
  const seen = new Set<string>();
  for (const item of data) {
    if (!item || typeof item !== "object" || Array.isArray(item)) {
      throw new Error("JSON 数组只能包含对象");
    }
    for (const k of Object.keys(item as Record<string, unknown>)) {
      if (!seen.has(k)) {
        seen.add(k);
        headers.push(k);
      }
    }
  }
  const rows = data.map((item) =>
    headers.map((h) => {
      const v = (item as Record<string, unknown>)[h];
      return v === undefined ? null : v;
    })
  );
  return { headers, rows };
}

/* ------------------------------------------------------------------ */
/* XML                                                                */
/* ------------------------------------------------------------------ */

interface XmlNode {
  name: string;
  attrs: Record<string, string>;
  children: XmlNode[];
  text: string;
}

function decodeXmlEntities(s: string): string {
  return s.replace(/&(#x[0-9a-fA-F]+|#\d+|amp|lt|gt|quot|apos);/g, (m, code: string) => {
    switch (code) {
      case "amp":
        return "&";
      case "lt":
        return "<";
      case "gt":
        return ">";
      case "quot":
        return '"';
      case "apos":
        return "'";
      default: {
        try {
          const cp = code.startsWith("#x")
            ? parseInt(code.slice(2), 16)
            : parseInt(code.slice(1), 10);
          return Number.isFinite(cp) ? String.fromCodePoint(cp) : m;
        } catch {
          return m;
        }
      }
    }
  });
}

function xmlNodeText(node: XmlNode): string {
  let out = node.text;
  for (const c of node.children) out += xmlNodeText(c);
  return out;
}

/**
 * XML 导入。支持两种结构：
 * 1) 本应用导出的新结构：<row><col name="列名">值</col>…</row>，
 *    null 用 <col name="列名" null="true"/> 表示，空元素是空字符串；
 * 2) 旧版导出 / 常见简写：<row><列名>值</列名>…</row>，文本 NULL 视为 null。
 * 只使用手写 tokenizer，不依赖浏览器 DOMParser（便于在 Node 里单测）。
 */
function parseXmlTree(text: string): XmlNode {
  const src = stripBom(text).trim();
  if (!src) throw new Error("XML 内容为空");

  const root: XmlNode = { name: "#root", attrs: {}, children: [], text: "" };
  const stack: XmlNode[] = [root];
  let i = 0;

  while (i < src.length) {
    const lt = src.indexOf("<", i);
    if (lt < 0) {
      stack[stack.length - 1].text += decodeXmlEntities(src.slice(i));
      break;
    }
    if (lt > i) stack[stack.length - 1].text += decodeXmlEntities(src.slice(i, lt));

    if (src.startsWith("<!--", lt)) {
      const end = src.indexOf("-->", lt + 4);
      if (end < 0) throw new Error("XML 解析失败：注释未闭合");
      i = end + 3;
      continue;
    }
    if (src.startsWith("<![CDATA[", lt)) {
      const end = src.indexOf("]]>", lt + 9);
      if (end < 0) throw new Error("XML 解析失败：CDATA 未闭合");
      stack[stack.length - 1].text += src.slice(lt + 9, end);
      i = end + 3;
      continue;
    }
    if (src.startsWith("<?", lt)) {
      const end = src.indexOf("?>", lt + 2);
      if (end < 0) throw new Error("XML 解析失败：处理指令未闭合");
      i = end + 2;
      continue;
    }
    if (src.startsWith("<!", lt)) {
      // DOCTYPE（可能带 [内部子集]）
      let j = lt + 2;
      let depth = 0;
      while (j < src.length) {
        const c = src[j];
        if (c === "[") depth++;
        else if (c === "]") depth--;
        else if (c === ">" && depth <= 0) break;
        j++;
      }
      if (j >= src.length) throw new Error("XML 解析失败：DOCTYPE 未闭合");
      i = j + 1;
      continue;
    }

    // 找到标签的结束 >（跳过引号内的 >）
    let j = lt + 1;
    let quote: string | null = null;
    while (j < src.length) {
      const c = src[j];
      if (quote) {
        if (c === quote) quote = null;
      } else if (c === '"' || c === "'") quote = c;
      else if (c === ">") break;
      j++;
    }
    if (j >= src.length) throw new Error("XML 解析失败：标签未闭合");
    const raw = src.slice(lt + 1, j);

    if (raw.trimStart().startsWith("/")) {
      const name = raw.trim().slice(1).trim();
      const top = stack.pop();
      if (!top || top === root || top.name !== name) {
        throw new Error(`XML 解析失败：闭合标签 </${name}> 不匹配`);
      }
      i = j + 1;
      continue;
    }

    const selfClosing = /\/\s*$/.test(raw);
    const body = selfClosing ? raw.replace(/\/\s*$/, "") : raw;
    let p = 0;
    while (p < body.length && !/\s/.test(body[p])) p++;
    const name = body.slice(0, p);
    if (!name) throw new Error("XML 解析失败：标签名为空");
    const attrs: Record<string, string> = {};
    const attrRe = /([^\s=]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
    const attrStr = body.slice(p);
    let m: RegExpExecArray | null;
    while ((m = attrRe.exec(attrStr))) {
      attrs[m[1]] = decodeXmlEntities(m[2] ?? m[3] ?? "");
    }
    const node: XmlNode = { name, attrs, children: [], text: "" };
    stack[stack.length - 1].children.push(node);
    if (!selfClosing) stack.push(node);
    i = j + 1;
  }
  if (stack.length > 1) {
    throw new Error(`XML 解析失败：<${stack[stack.length - 1].name}> 未闭合`);
  }
  return root;
}

/** 从一批 <row> / <record> 节点还原 { headers, rows }。 */
function rowsFromRowNodes(rowNodes: XmlNode[]): ParsedRows {
  if (rowNodes.length === 0) throw new Error("XML 中未找到 <row> 记录");

  const headers: string[] = [];
  const seen = new Set<string>();
  const objects: Record<string, unknown>[] = [];

  for (const rn of rowNodes) {
    const cells: Record<string, unknown> = {};
    for (const child of rn.children) {
      let name = child.attrs.name;
      let val: unknown;
      if (name !== undefined) {
        // 新结构：<col name="x">…</col> / <col name="x" null="true"/>
        const isNull =
          child.attrs.null?.toLowerCase() === "true" ||
          child.attrs.nil?.toLowerCase() === "true";
        val = isNull ? null : xmlNodeText(child);
      } else {
        // 旧结构：<列名>文本</列名>，文本 NULL 代表 null
        name = child.name;
        const txt = xmlNodeText(child);
        val = txt === "NULL" ? null : txt;
      }
      if (!seen.has(name)) {
        seen.add(name);
        headers.push(name);
      }
      cells[name] = val;
    }
    objects.push(cells);
  }

  const rows = objects.map((o) => headers.map((h) => (h in o ? o[h] : null)));
  return { headers, rows };
}

/** 单表 XML：抓整棵树里的 <row>（兼容旧结构）。 */
export function parseXmlRows(text: string): ParsedRows {
  const root = parseXmlTree(text);
  const rowNodes: XmlNode[] = [];
  const collectRows = (node: XmlNode) => {
    for (const child of node.children) {
      const lower = child.name.toLowerCase();
      if (lower === "row" || lower === "record") rowNodes.push(child);
      else collectRows(child);
    }
  };
  collectRows(root);
  return rowsFromRowNodes(rowNodes);
}

/**
 * 多表 XML：<database name="库"><table name="表"><row>…</row></table>…</database>。
 * 没有 <table> 层级时退回单表解析。
 */
export function parseXmlDatasets(text: string): ParsedDataset[] {
  const root = parseXmlTree(text);
  const tables: XmlNode[] = [];
  const collectTables = (node: XmlNode) => {
    for (const child of node.children) {
      const lower = child.name.toLowerCase();
      if (lower === "table") tables.push(child);
      else if (lower !== "row" && lower !== "record") collectTables(child);
    }
  };
  collectTables(root);
  if (tables.length === 0) {
    return [{ source: "xml", table: "", rows: parseXmlRows(text) }];
  }
  return tables.map((t) => {
    const rowNodes: XmlNode[] = [];
    const collectRows = (node: XmlNode) => {
      for (const c of node.children) {
        const l = c.name.toLowerCase();
        if (l === "row" || l === "record") rowNodes.push(c);
        else collectRows(c);
      }
    };
    collectRows(t);
    const name = t.attrs.name || t.attrs.table || "";
    return {
      source: name || "table",
      table: name,
      schema: t.attrs.schema || undefined,
      database: t.attrs.database || undefined,
      rows: rowsFromRowNodes(rowNodes),
    };
  });
}

/**
 * 多表 JSON：{ "表名": [ {列:值} ] }（本应用导出的形态）；
 * 顶层是数组时退回单表。跨 schema 同名表导出的键是 "schema.table"。
 */
export function parseJsonDatasets(text: string): ParsedDataset[] {
  let data: unknown;
  try {
    data = JSON.parse(stripBom(text));
  } catch (e) {
    throw new Error("JSON 解析失败：" + (e instanceof Error ? e.message : String(e)));
  }
  if (Array.isArray(data)) {
    return [{ source: "json", table: "", rows: parseJsonRows(text) }];
  }
  if (!data || typeof data !== "object") {
    throw new Error("JSON 需为对象数组，或 { 表名: [对象] } 形式");
  }
  const out: ParsedDataset[] = [];
  for (const [key, val] of Object.entries(data as Record<string, unknown>)) {
    if (!Array.isArray(val)) continue;
    const dot = key.lastIndexOf(".");
    const schema = dot > 0 ? key.slice(0, dot) : "";
    const table = dot > 0 ? key.slice(dot + 1) : key;
    out.push({
      source: key,
      table,
      schema: schema || undefined,
      rows: parseJsonRows(JSON.stringify(val)),
    });
  }
  if (out.length === 0) throw new Error("JSON 里没有数组形式的数据表");
  return out;
}

/* ------------------------------------------------------------------ */
/* SQL                                                                */
/* ------------------------------------------------------------------ */

function readQuoted(src: string, start: number, quote: string, backslash: boolean): number {
  let j = start + 1;
  while (j < src.length) {
    const c = src[j];
    if (backslash && c === "\\") {
      j += 2;
      continue;
    }
    if (c === quote) {
      if (src[j + 1] === quote) {
        j += 2;
        continue;
      }
      return j + 1;
    }
    j++;
  }
  return src.length;
}

function isOnlyComments(s: string): boolean {
  return /^(\s|--[^\n]*(\n|$)|\/\*[\s\S]*?\*\/)*$/.test(s);
}

/**
 * 已累积的语句是否是「程序体」——CREATE PROCEDURE / FUNCTION / TRIGGER / EVENT。
 * 只有这些语句的 BEGIN…END 内部才允许出现分号而不切分；
 * 事务的 `BEGIN;` 不匹配，否则会把后面的语句全部粘成一条。
 * 前导的空白 / 行注释 / 块注释要跳过：脚本里过程前面写一段说明很常见。
 */
const PROGRAM_HEAD =
  /^(?:\s|--[^\n]*\n|\/\*[\s\S]*?\*\/)*CREATE\s+(OR\s+REPLACE\s+)?(DEFINER\s*=\s*\S+\s*)?(PROCEDURE|FUNCTION|TRIGGER|EVENT)\b/i;

/**
 * 按分号拆分 SQL 脚本：正确跳过字符串、带引号标识符、行/块注释和
 * PostgreSQL 的 $tag$…$tag$ 字符串。MySQL / ClickHouse 的字符串支持反斜杠转义。
 * 另外保护存储过程 / 函数体的 BEGIN…END：体内的分号不能被切掉。
 */
export function splitSqlStatements(text: string, dbType?: string): string[] {
  const src = stripBom(text);
  const backslashStrings = dbType === "mysql" || dbType === "clickhouse";
  const hashComments = dbType === "mysql";
  const out: string[] = [];
  let cur = "";
  let i = 0;
  // 程序体块状态：depth > 0 时遇到的分号留在语句里
  let program = false;
  let depth = 0;

  while (i < src.length) {
    const ch = src[i];

    if (ch === "-" && src[i + 1] === "-") {
      if (dbType !== "mysql" || i + 2 >= src.length || /\s/.test(src[i + 2])) {
        const nl = src.indexOf("\n", i);
        const end = nl < 0 ? src.length : nl + 1;
        cur += src.slice(i, end);
        i = end;
        continue;
      }
    }
    if (hashComments && ch === "#") {
      const nl = src.indexOf("\n", i);
      const end = nl < 0 ? src.length : nl + 1;
      cur += src.slice(i, end);
      i = end;
      continue;
    }
    if (ch === "/" && src[i + 1] === "*") {
      const end = src.indexOf("*/", i + 2);
      if (end < 0) {
        cur += src.slice(i);
        i = src.length;
        break;
      }
      cur += src.slice(i, end + 2);
      i = end + 2;
      continue;
    }
    if (ch === "'") {
      // PostgreSQL 的 E'...' 转义字符串：反斜杠仍是转义符
      let escape = backslashStrings;
      if (!escape && dbType === "postgresql" && i > 0) {
        const prev = src[i - 1];
        if ((prev === "E" || prev === "e") && (i < 2 || !/[A-Za-z0-9_$]/.test(src[i - 2]))) {
          escape = true;
        }
      }
      const end = readQuoted(src, i, "'", escape);
      cur += src.slice(i, end);
      i = end;
      continue;
    }
    if (ch === '"') {
      const end = readQuoted(src, i, '"', backslashStrings);
      cur += src.slice(i, end);
      i = end;
      continue;
    }
    if (ch === "`") {
      const end = readQuoted(src, i, "`", false);
      cur += src.slice(i, end);
      i = end;
      continue;
    }
    if (ch === "$") {
      const m = /^\$([A-Za-z_][A-Za-z0-9_]*)?\$/.exec(src.slice(i));
      if (m) {
        const tag = m[0];
        const end = src.indexOf(tag, i + tag.length);
        if (end < 0) {
          cur += src.slice(i);
          i = src.length;
          break;
        }
        cur += src.slice(i, end + tag.length);
        i = end + tag.length;
        continue;
      }
    }
    // 标识符按整词读取：BEGIN / END / IF / CASE / LOOP 要按词判断，
    // 否则 begin_date、endif_flag 这类列名会被误当成块边界。
    if (/[A-Za-z_]/.test(ch) && (i === 0 || !/[A-Za-z0-9_$]/.test(src[i - 1]))) {
      let j = i;
      while (j < src.length && /[A-Za-z0-9_$]/.test(src[j])) j++;
      const word = src.slice(i, j);
      const up = word.toUpperCase();
      if (up === "BEGIN") {
        if (depth === 0 && PROGRAM_HEAD.test(cur)) {
          program = true;
          depth = 1;
        } else if (program) {
          depth++;
        }
      } else if (up === "END") {
        if (program && depth > 0) {
          depth--;
          // END IF / END LOOP / END CASE 共用同一个 END，后面的关键字不能再算一个开头
          const paired = /^\s+(IF|CASE|LOOP|WHILE|REPEAT|FOR)\b/i.exec(src.slice(j));
          if (paired) {
            cur += word + src.slice(j, j + paired[0].length);
            i = j + paired[0].length;
            continue;
          }
        }
      } else if (
        program &&
        depth > 0 &&
        (up === "IF" || up === "CASE" || up === "LOOP" || up === "WHILE" || up === "REPEAT")
      ) {
        depth++;
      }
      cur += word;
      i = j;
      continue;
    }
    if (ch === ";") {
      if (program && depth > 0) {
        // 块内分号：不能切
        cur += ch;
        i++;
        continue;
      }
      const stmt = cur.trim();
      if (stmt && !isOnlyComments(stmt)) out.push(stmt);
      cur = "";
      program = false;
      depth = 0;
      i++;
      continue;
    }
    cur += ch;
    i++;
  }
  const last = cur.trim();
  if (last && !isOnlyComments(last)) out.push(last);
  return out;
}

/* ------------------------------------------------------------------ */
/* 列映射 + 值归一化                                                   */
/* ------------------------------------------------------------------ */

export interface ImportColumnMapping {
  fileIndex: number;
  column: ImportColumnMeta;
}

export interface ImportPlan {
  /** 与目标表列顺序一致；只包含能从文件表头匹配到的列 */
  columns: ImportColumnMapping[];
  /** 文件里有、但目标表没有对应列的列名（提示用） */
  ignoredHeaders: string[];
  /** 目标表存在但文件里没有的列（走数据库默认值 / 报错） */
  missingColumns: string[];
  /** 被自动跳过的自增 / 生成列 */
  skippedColumns: string[];
}

/**
 * 按列名把文件表头映射到目标表的可写列：
 * - 自动跳过自增列和生成列（不是「跳过所有主键」——自然主键必须导入）
 * - 先精确匹配，再大小写不敏感匹配
 * - 结果按目标表列顺序排列
 */
export function buildImportPlan(
  columns: ImportColumnMeta[],
  headers: string[]
): ImportPlan {
  const trimmed = headers.map((h) => h.trim());
  const used = new Set<number>();
  const mapping: ImportColumnMapping[] = [];
  const skippedColumns: string[] = [];

  const candidates: ImportColumnMeta[] = [];
  for (const c of columns) {
    if (c.autoIncrement || (c.generated && c.generated.trim() !== "")) {
      skippedColumns.push(c.name);
    } else {
      candidates.push(c);
    }
  }

  for (let pass = 0; pass < 2; pass++) {
    for (const col of candidates) {
      if (mapping.some((m) => m.column.name === col.name)) continue;
      let idx = -1;
      for (let h = 0; h < headers.length; h++) {
        if (used.has(h)) continue;
        const hit =
          pass === 0
            ? headers[h] === col.name
            : trimmed[h].toLowerCase() === col.name.toLowerCase();
        if (hit) {
          idx = h;
          break;
        }
      }
      if (idx >= 0) {
        used.add(idx);
        mapping.push({ fileIndex: idx, column: col });
      }
    }
  }

  const order = new Map(columns.map((c, i) => [c.name, i]));
  mapping.sort((a, b) => order.get(a.column.name)! - order.get(b.column.name)!);

  const mappedNames = new Set(mapping.map((m) => m.column.name));
  const ignoredHeaders: string[] = [];
  for (let h = 0; h < headers.length; h++) {
    if (used.has(h)) continue;
    // 自增列 / 生成列对应的表头属于正常跳过，不当成「未匹配列」告警
    if (skippedColumns.some((n) => n.toLowerCase() === trimmed[h].toLowerCase())) continue;
    ignoredHeaders.push(headers[h]);
  }
  const missingColumns = candidates
    .filter((c) => !mappedNames.has(c.name))
    .map((c) => c.name);

  return { columns: mapping, ignoredHeaders, missingColumns, skippedColumns };
}

function mysqlDatePart(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return (
    `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ` +
    `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${String(d.getMilliseconds()).padStart(3, "0")}`
  );
}

/** 导出/读库得到的 RFC3339 样式时间 → 数据库可接受的 "YYYY-MM-DD HH:mm:ss[.fff]"（UTC 部件） */
function normalizeTimestampString(s: string): string | null {
  const m = /^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:?\d{2})?$/.exec(s.trim());
  if (!m) return null;
  const frac = m[3] ? "." + m[3] : "";
  return `${m[1]} ${m[2]}${frac}`;
}

function isJsonColumn(dataType: string): boolean {
  return /\bjsonb?\b/i.test(dataType);
}

function isBooleanColumn(dataType: string): boolean {
  return /\bbool(ean)?\b/i.test(dataType);
}

function isTimestampColumn(dataType: string): boolean {
  return /timestamp|datetime/i.test(dataType);
}

/**
 * 把解析出的原始值（通常是字符串）按目标列类型归一化，尽量保证 INSERT 后读回一致：
 * - JSON/JSONB：对象 → JSON 文本；字符串保持（"null" 要能作为 JSON null 存进去）
 * - boolean：true/false、1/0、t/f 等文本 → 布尔
 * - 数值类列上的 true/false（来自 JSON/Excel）→ 1/0（MySQL 会把 'true' 静默转成 0）
 * - timestamp/datetime：RFC3339 的 T/Z → "YYYY-MM-DD HH:mm:ss[.fff]"
 * - 数值列的空字符串 → null
 * - 其余交给数据库隐式转换；null 永远是 SQL NULL
 */
export function coerceImportValue(
  value: unknown,
  column: ImportColumnMeta,
  dbType?: string
): unknown {
  const dataType = (column.dataType || "").toLowerCase();
  if (value === null || value === undefined) return null;

  if (value instanceof Date) {
    if (isNaN(value.getTime())) return null;
    if (dataType === "date") {
      const p = (n: number) => String(n).padStart(2, "0");
      return `${value.getFullYear()}-${p(value.getMonth() + 1)}-${p(value.getDate())}`;
    }
    if (isTimestampColumn(dataType)) return mysqlDatePart(value);
    return mysqlDatePart(value);
  }

  if (isJsonColumn(dataType)) {
    if (typeof value === "string") return value;
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }

  if (isBooleanColumn(dataType)) {
    if (typeof value === "boolean") return value;
    if (typeof value === "number") return value !== 0;
    const s = String(value).trim().toLowerCase();
    if (["true", "t", "yes", "y", "on", "1"].includes(s)) return true;
    if (["false", "f", "no", "n", "off", "0"].includes(s)) return false;
    if (s === "") return null;
    return value;
  }

  // MySQL 的 BOOLEAN 实际是 tinyint(1)；文本 'true' 直接塞给整型会隐式变 0。
  const numericLike = /int|decimal|numeric|float|double|real|number/i.test(dataType);
  if (numericLike) {
    if (typeof value === "boolean") return value ? 1 : 0;
    if (typeof value === "string") {
      const s = value.trim().toLowerCase();
      if (s === "true") return 1;
      if (s === "false") return 0;
      if (s === "") return null;
    }
    return value;
  }

  if (isTimestampColumn(dataType)) {
    if (typeof value === "string") {
      // 带时区的 timestamptz 保留时区信息；其余去掉 T/Z 写成标准时间字面量
      if (/with time zone|timestamptz/i.test(dataType) && /[zZ]|[+-]\d{2}:?\d{2}$/.test(value.trim())) {
        return value;
      }
      const norm = normalizeTimestampString(value);
      return norm ?? value;
    }
    return value;
  }

  if (dataType === "date") {
    if (typeof value === "string") {
      const m = /^(\d{4}-\d{2}-\d{2})/.exec(value.trim());
      if (m) return m[1];
    }
    return value;
  }

  // 文本类列：保持原样（包括空字符串）。
  if (typeof value === "string" && value === "") {
    if (!/char|text|string|clob|uuid|enum|set|json/i.test(dataType)) return null;
  }
  return value;
}

/* ------------------------------------------------------------------ */
/* Excel                                                              */
/* ------------------------------------------------------------------ */

/** Excel 里描述「sheet ↔ 库表」映射的保留工作表名（与 exportFormats 保持一致）。 */
export const XLSX_META_SHEET = "_meta";

type XLSXModule = typeof import("xlsx");

/** 把一个工作表读成 { headers, rows }：首行是表头，按列名对应。 */
function sheetToParsedRows(
  XLSX: XLSXModule,
  ws: import("xlsx").WorkSheet | undefined
): ParsedRows {
  if (!ws) return { headers: [], rows: [] };
  const aoa = XLSX.utils.sheet_to_json<unknown[]>(ws, {
    header: 1,
    raw: true,
    defval: null,
    blankrows: false,
  });
  if (aoa.length === 0) return { headers: [], rows: [] };
  const headers = (aoa[0] as unknown[]).map((h) => String(h ?? "").trim());
  while (headers.length > 0 && headers[headers.length - 1] === "") headers.pop();
  const rows = aoa.slice(1).map((r) => {
    const arr = (r as unknown[]) ?? [];
    return headers.map((_, i) => {
      const v = arr[i];
      return v === undefined ? null : v;
    });
  });
  const nonEmpty = rows.filter((r) => r.some((v) => v !== null));
  return { headers, rows: nonEmpty };
}

/** 读取首个工作表为 { headers, rows }。首行是表头，用列名而不是位置对应。 */
export async function readExcelRows(buffer: ArrayBuffer): Promise<ParsedRows> {
  const XLSX = await import("xlsx");
  const wb = XLSX.read(buffer, { cellDates: true });
  const first = wb.SheetNames[0];
  if (!first) throw new Error("Excel 文件中没有工作表");
  return sheetToParsedRows(XLSX, wb.Sheets[first]);
}

/** 解析 _meta 工作表：sheet → 真实库表。缺配置时返回空表。 */
function readXlsxMeta(
  XLSX: XLSXModule,
  wb: import("xlsx").WorkBook
): Map<string, { table: string; schema?: string; database?: string }> {
  const out = new Map<string, { table: string; schema?: string; database?: string }>();
  const ws = wb.Sheets[XLSX_META_SHEET];
  if (!ws) return out;
  const aoa = XLSX.utils.sheet_to_json<unknown[]>(ws, {
    header: 1,
    raw: true,
    defval: "",
    blankrows: false,
  });
  if (aoa.length < 2) return out;
  const head = (aoa[0] as unknown[]).map((h) => String(h ?? "").trim().toLowerCase());
  const col = (name: string) => head.indexOf(name);
  const iSheet = col("sheet");
  const iTable = col("table");
  if (iSheet < 0 || iTable < 0) return out;
  const iDb = col("database");
  const iSchema = col("schema");
  for (const row of aoa.slice(1)) {
    const arr = row as unknown[];
    const sheet = String(arr[iSheet] ?? "").trim();
    const table = String(arr[iTable] ?? "").trim();
    if (!sheet || !table) continue;
    out.set(sheet, {
      table,
      schema: iSchema >= 0 ? String(arr[iSchema] ?? "").trim() || undefined : undefined,
      database: iDb >= 0 ? String(arr[iDb] ?? "").trim() || undefined : undefined,
    });
  }
  return out;
}

/**
 * 读取多 sheet Excel：每个数据 sheet 一个数据集，_meta 提供「sheet → 真实表名」映射。
 * 没有 _meta 时用 sheet 名当表名。
 */
export async function readExcelDatasets(buffer: ArrayBuffer): Promise<ParsedDataset[]> {
  const XLSX = await import("xlsx");
  const wb = XLSX.read(buffer, { cellDates: true });
  const meta = readXlsxMeta(XLSX, wb);
  const out: ParsedDataset[] = [];
  for (const name of wb.SheetNames) {
    if (name === XLSX_META_SHEET) continue;
    const rows = sheetToParsedRows(XLSX, wb.Sheets[name]);
    if (rows.headers.length === 0) continue;
    const m = meta.get(name);
    out.push({
      source: name,
      table: m?.table || name,
      schema: m?.schema,
      database: m?.database,
      rows,
    });
  }
  if (out.length === 0) throw new Error("Excel 里没有可导入的数据工作表");
  return out;
}

/**
 * 读取 CSV 包的 zip（本应用导出的形态）：
 * metadata.json 描述「文件 ↔ 库表」，每个 .csv 一个数据集。
 * 没有 metadata.json 时按文件名去掉扩展名当表名。
 */
export async function readZipDatasets(buffer: ArrayBuffer): Promise<ParsedDataset[]> {
  const { unzipSync, strFromU8 } = await import("fflate");
  const entries = unzipSync(new Uint8Array(buffer));
  const names = Object.keys(entries);
  const manifestName = names.find((n) => /(^|\/)(metadata|manifest)\.json$/i.test(n));

  const meta = new Map<string, { table?: string; schema?: string; database?: string }>();
  if (manifestName) {
    try {
      const parsed = JSON.parse(strFromU8(entries[manifestName])) as {
        files?: Array<{ file?: string; table?: string; schema?: string; database?: string }>;
      };
      for (const f of parsed.files ?? []) {
        if (f?.file) meta.set(f.file, { table: f.table, schema: f.schema, database: f.database });
      }
    } catch {
      /* 清单坏了就按文件名推断，不阻断导入 */
    }
  }

  const out: ParsedDataset[] = [];
  for (const name of names) {
    if (name.endsWith("/") || !/\.csv$/i.test(name)) continue;
    const base = name.split("/").pop() ?? name;
    const rows = parseCsv(strFromU8(entries[name]));
    if (rows.headers.length === 0) continue;
    const m = meta.get(base) ?? meta.get(name);
    out.push({
      source: base,
      table: m?.table || base.replace(/\.csv$/i, ""),
      schema: m?.schema,
      database: m?.database,
      rows,
    });
  }
  if (out.length === 0) throw new Error("zip 里没有找到 CSV 数据文件");
  return out;
}

/** 把单元格值转为可写进 xlsx 的值：null → 空白，对象 → JSON 文本，其余保留原始类型。 */
export function toExcelCell(v: unknown): unknown {
  if (v === null || v === undefined) return null;
  if (typeof v === "object" && !(v instanceof Date)) return JSON.stringify(v);
  return v;
}
