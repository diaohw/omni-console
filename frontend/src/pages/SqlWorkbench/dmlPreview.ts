import { quoteIdent } from "./exportFormats";

/**
 * DML 变更只读预览：把简单 INSERT / UPDATE / DELETE 改写为等价只读 SELECT。
 * 无法安全改写（多语句、缺少 WHERE、多表 UPDATE、DEFAULT 值等）时明确返回不支持原因。
 */
export type DmlPreviewResult =
  | {
      ok: true;
      kind: "insert" | "update" | "delete";
      previewSql: string;
      note: string;
    }
  | { ok: false; reason: string };

interface ScanState {
  quote: string | null;
  depth: number;
  lineComment: boolean;
  blockComment: boolean;
}

function advanceState(sql: string, i: number, st: ScanState): number {
  const ch = sql[i];
  const next = i + 1 < sql.length ? sql[i + 1] : "";
  if (st.lineComment) {
    if (ch === "\n") st.lineComment = false;
    return i + 1;
  }
  if (st.blockComment) {
    if (ch === "*" && next === "/") {
      st.blockComment = false;
      return i + 2;
    }
    return i + 1;
  }
  if (st.quote) {
    if (ch === "\\" && st.quote !== "`") return i + 2;
    if (ch === st.quote) {
      if (next === st.quote) return i + 2;
      st.quote = null;
    }
    return i + 1;
  }
  if (ch === "'" || ch === '"' || ch === "`") {
    st.quote = ch;
    return i + 1;
  }
  if (ch === "-" && next === "-") {
    st.lineComment = true;
    return i + 2;
  }
  if (ch === "#") {
    st.lineComment = true;
    return i + 1;
  }
  if (ch === "/" && next === "*") {
    st.blockComment = true;
    return i + 2;
  }
  if (ch === "(") st.depth += 1;
  else if (ch === ")" && st.depth > 0) st.depth -= 1;
  return i + 1;
}

function isWordChar(ch: string): boolean {
  return /[A-Za-z0-9_$]/.test(ch);
}

/** 查找顶层关键字（不在引号/注释/括号内），返回起始下标或 -1。 */
function findTopLevelKeyword(sql: string, keyword: string, from = 0): number {
  const st: ScanState = { quote: null, depth: 0, lineComment: false, blockComment: false };
  const kw = keyword.toLowerCase();
  let i = from;
  while (i < sql.length) {
    const before = i;
    const ch = sql[i];
    const next = i + 1 < sql.length ? sql[i + 1] : "";
    const plain = !st.quote && !st.lineComment && !st.blockComment;
    if (plain && st.depth === 0 && ch.toLowerCase() === kw[0]) {
      const piece = sql.slice(i, i + kw.length).toLowerCase();
      const prev = i > 0 ? sql[i - 1] : "";
      const after = i + kw.length < sql.length ? sql[i + kw.length] : "";
      if (piece === kw && !isWordChar(prev) && !isWordChar(after)) return i;
    }
    const ni = advanceState(sql, i, st);
    i = ni > before ? ni : before + 1;
    void next;
  }
  return -1;
}

function hasTopLevelChar(sql: string, target: string): boolean {
  const st: ScanState = { quote: null, depth: 0, lineComment: false, blockComment: false };
  let i = 0;
  while (i < sql.length) {
    const plain = !st.quote && !st.lineComment && !st.blockComment;
    if (plain && st.depth === 0 && sql[i] === target) return true;
    const ni = advanceState(sql, i, st);
    i = ni > i ? ni : i + 1;
  }
  return false;
}

/** 在引号/注释之外查找完整关键字（不区分括号层级）。 */
function hasKeywordOutsideQuotes(sql: string, keyword: string): boolean {
  const st: ScanState = { quote: null, depth: 0, lineComment: false, blockComment: false };
  const kw = keyword.toLowerCase();
  let i = 0;
  while (i < sql.length) {
    const before = i;
    const plain = !st.quote && !st.lineComment && !st.blockComment;
    if (plain && sql.slice(i, i + kw.length).toLowerCase() === kw) {
      const prev = i > 0 ? sql[i - 1] : "";
      const after = i + kw.length < sql.length ? sql[i + kw.length] : "";
      if (!isWordChar(prev) && !isWordChar(after)) return true;
    }
    const ni = advanceState(sql, i, st);
    i = ni > before ? ni : before + 1;
  }
  return false;
}

function findMatchingParen(sql: string, openIdx: number): number {
  let depth = 0;
  let i = openIdx;
  while (i < sql.length) {
    const ch = sql[i];
    const next = i + 1 < sql.length ? sql[i + 1] : "";
    if (ch === "'" || ch === '"' || ch === "`") {
      const quote = ch;
      i += 1;
      while (i < sql.length) {
        if (sql[i] === "\\" && quote !== "`") {
          i += 2;
          continue;
        }
        if (sql[i] === quote) {
          if (i + 1 < sql.length && sql[i + 1] === quote) {
            i += 2;
            continue;
          }
          i += 1;
          break;
        }
        i += 1;
      }
      continue;
    }
    if (ch === "-" && next === "-") {
      i += 2;
      while (i < sql.length && sql[i] !== "\n") i += 1;
      continue;
    }
    if (ch === "/" && next === "*") {
      i += 2;
      while (i + 1 < sql.length && !(sql[i] === "*" && sql[i + 1] === "/")) i += 1;
      i = Math.min(sql.length, i + 2);
      continue;
    }
    if (ch === "(") depth += 1;
    else if (ch === ")") {
      depth -= 1;
      if (depth === 0) return i;
    }
    i += 1;
  }
  return -1;
}

function splitTopLevel(sql: string, sep: string): string[] {
  const parts: string[] = [];
  const st: ScanState = { quote: null, depth: 0, lineComment: false, blockComment: false };
  let start = 0;
  let i = 0;
  while (i < sql.length) {
    const plain = !st.quote && !st.lineComment && !st.blockComment;
    if (plain && st.depth === 0 && sql[i] === sep) {
      parts.push(sql.slice(start, i));
      start = i + 1;
      i += 1;
      continue;
    }
    const ni = advanceState(sql, i, st);
    i = ni > i ? ni : i + 1;
  }
  parts.push(sql.slice(start));
  return parts;
}

function cleanStatement(sql: string): { text: string } | { error: string } {
  let s = sql.trim();
  // 去掉末尾分号；如果还有分号说明是多语句，不支持
  while (s.endsWith(";")) s = s.slice(0, -1).trim();
  if (!s) return { error: "请输入要预览的 SQL" };
  if (hasTopLevelChar(s, ";")) {
    return { error: "不支持多语句 DML 预览，请只选中一条 INSERT / UPDATE / DELETE" };
  }
  return { text: s };
}

function previewInsert(sql: string, dbType?: string): DmlPreviewResult {
  const m = /^insert\s+into\s+/i.exec(sql);
  if (!m) return { ok: false, reason: "仅支持 INSERT INTO ... (列...) VALUES (...) 形式" };
  const rest = sql.slice(m[0].length);
  const openCols = rest.indexOf("(");
  if (openCols < 0) {
    return { ok: false, reason: "INSERT 未显式列清单，无法安全生成预览" };
  }
  const table = rest.slice(0, openCols).trim();
  if (!table) return { ok: false, reason: "缺少目标表名" };
  if (hasTopLevelChar(table, ",")) return { ok: false, reason: "不支持多表 INSERT 预览" };
  const closeCols = findMatchingParen(rest, openCols);
  if (closeCols < 0) return { ok: false, reason: "INSERT 列清单括号不匹配" };
  const cols = splitTopLevel(rest.slice(openCols + 1, closeCols), ",").map((c) => c.trim());
  if (cols.length === 0 || cols.some((c) => !c)) {
    return { ok: false, reason: "INSERT 列清单为空" };
  }
  let afterCols = rest.slice(closeCols + 1).trimStart();
  const vm = /^values\s+/i.exec(afterCols);
  if (!vm) return { ok: false, reason: "仅支持 INSERT ... VALUES (...) 形式（不支持 INSERT ... SELECT）" };
  afterCols = afterCols.slice(vm[0].length).trimStart();
  if (afterCols[0] !== "(") return { ok: false, reason: "VALUES 缺少左括号" };
  const closeVals = findMatchingParen(afterCols, 0);
  if (closeVals < 0) return { ok: false, reason: "VALUES 括号不匹配" };
  const tail = afterCols.slice(closeVals + 1).trim();
  if (tail) {
    return { ok: false, reason: "仅支持单行 INSERT ... VALUES (...)，不支持多行或附加子句" };
  }
  const vals = splitTopLevel(afterCols.slice(1, closeVals), ",").map((v) => v.trim());
  if (vals.length !== cols.length) {
    return { ok: false, reason: `列数（${cols.length}）与值个数（${vals.length}）不一致` };
  }
  if (vals.some((v) => /^default$/i.test(v))) {
    return { ok: false, reason: "包含 DEFAULT 值，无法生成等价 SELECT 预览" };
  }
  const projections = cols.map((c, i) => `${vals[i]} AS ${quoteIdent(c, dbType)}`);
  const fromDual = dbType === "dm" ? " FROM DUAL" : "";
  return {
    ok: true,
    kind: "insert",
    previewSql: `SELECT ${projections.join(", ")}${fromDual}`,
    note: "只读预览：按 INSERT 的字面值生成一行 SELECT 结果（不写入数据）",
  };
}

function previewUpdate(sql: string): DmlPreviewResult {
  const m = /^update\s+/i.exec(sql);
  if (!m) return { ok: false, reason: "无法识别 UPDATE 语句" };
  const rest = sql.slice(m[0].length);
  const setIdx = findTopLevelKeyword(rest, "set");
  if (setIdx < 0) return { ok: false, reason: "UPDATE 缺少 SET 子句" };
  const table = rest.slice(0, setIdx).trim();
  if (!table) return { ok: false, reason: "缺少目标表名" };
  if (hasTopLevelChar(table, ",") || findTopLevelKeyword(table, "join") >= 0) {
    return { ok: false, reason: "不支持多表 UPDATE 预览" };
  }
  const afterSet = rest.slice(setIdx + 3);
  const whereIdx = findTopLevelKeyword(afterSet, "where");
  if (whereIdx < 0) {
    return { ok: false, reason: "UPDATE 缺少 WHERE 条件，无法安全生成只读预览" };
  }
  const assignments = afterSet.slice(0, whereIdx).trim();
  const cond = afterSet.slice(whereIdx + 5).trim();
  if (!assignments) return { ok: false, reason: "UPDATE 的 SET 子句为空" };
  if (hasKeywordOutsideQuotes(assignments, "default")) {
    return { ok: false, reason: "SET 包含 DEFAULT 值，无法生成等价 SELECT 预览" };
  }
  if (!cond) return { ok: false, reason: "UPDATE 的 WHERE 条件为空" };
  return {
    ok: true,
    kind: "update",
    previewSql: `SELECT * FROM ${table} WHERE ${cond}`,
    note: "只读预览：查看 UPDATE 将影响的行（更新前数据）；SET 赋值不会执行",
  };
}

function previewDelete(sql: string): DmlPreviewResult {
  const m = /^delete\s+/i.exec(sql);
  if (!m) return { ok: false, reason: "无法识别 DELETE 语句" };
  let rest = sql.slice(m[0].length).trimStart();
  if (/^from\s+/i.test(rest)) rest = rest.replace(/^from\s+/i, "");
  const whereIdx = findTopLevelKeyword(rest, "where");
  if (whereIdx < 0) {
    return { ok: false, reason: "DELETE 缺少 WHERE 条件，无法安全生成只读预览" };
  }
  const table = rest.slice(0, whereIdx).trim();
  const cond = rest.slice(whereIdx + 5).trim();
  if (!table) return { ok: false, reason: "缺少目标表名" };
  if (hasTopLevelChar(table, ",") || findTopLevelKeyword(table, "using") >= 0) {
    return { ok: false, reason: "不支持多表 DELETE 预览" };
  }
  if (!cond) return { ok: false, reason: "DELETE 的 WHERE 条件为空" };
  return {
    ok: true,
    kind: "delete",
    previewSql: `SELECT * FROM ${table} WHERE ${cond}`,
    note: "只读预览：查看 DELETE 将影响的行（删除前数据）；删除不会执行",
  };
}

export function buildDmlPreview(sql: string, dbType?: string): DmlPreviewResult {
  const cleaned = cleanStatement(sql);
  if ("error" in cleaned) return { ok: false, reason: cleaned.error };
  const text = cleaned.text;
  if (/^insert\b/i.test(text)) return previewInsert(text, dbType);
  if (/^update\b/i.test(text)) return previewUpdate(text);
  if (/^delete\b/i.test(text)) return previewDelete(text);
  return {
    ok: false,
    reason: "仅支持 INSERT / UPDATE / DELETE 语句的只读预览",
  };
}