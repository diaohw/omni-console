/**
 * SQL 参数模板识别与替换。
 *
 * 支持 `?`（位置参数）、`:name`、`${name}`、`#{name}`。
 * 只识别字符串字面量/注释之外的占位符；替换值按原文直接拼接，不做引号或转义处理，
 * 调用方必须在执行前明确提示用户自行处理字符串引号。
 */
export type SqlParamStyle = "positional" | "named";

export interface SqlParam {
  /** 参数唯一键：位置参数为 ?1/?2...，命名参数为参数名 */
  key: string;
  /** 输入框中展示的占位符原文（如 :id、${name}、?） */
  token: string;
  label: string;
  style: SqlParamStyle;
}

interface ParamOccurrence {
  start: number;
  end: number;
  param: SqlParam;
}

function isIdentStart(ch: string): boolean {
  return /[A-Za-z_\u4e00-\u9fa5]/.test(ch);
}

function isIdentPart(ch: string): boolean {
  return /[A-Za-z0-9_$\u4e00-\u9fa5]/.test(ch);
}

function scanOccurrences(sql: string): ParamOccurrence[] {
  const out: ParamOccurrence[] = [];
  let positional = 0;
  let i = 0;
  const n = sql.length;

  const addNamed = (start: number, end: number, name: string, token: string) => {
    out.push({
      start,
      end,
      param: { key: name, token, label: name, style: "named" },
    });
  };

  while (i < n) {
    const ch = sql[i];
    const next = i + 1 < n ? sql[i + 1] : "";

    // 单引号字符串 / 双引号标识符 / 反引号标识符
    if (ch === "'" || ch === '"' || ch === "`") {
      const quote = ch;
      i += 1;
      while (i < n) {
        if (sql[i] === "\\" && quote !== "`") {
          i += 2;
          continue;
        }
        if (sql[i] === quote) {
          if (i + 1 < n && sql[i + 1] === quote) {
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

    // 行注释
    if (ch === "-" && next === "-") {
      i += 2;
      while (i < n && sql[i] !== "\n") i += 1;
      continue;
    }
    // MySQL # 注释（#{} 占位符优先在下面识别）
    if (ch === "#" && next !== "{") {
      i += 1;
      while (i < n && sql[i] !== "\n") i += 1;
      continue;
    }
    // 块注释
    if (ch === "/" && next === "*") {
      i += 2;
      while (i + 1 < n && !(sql[i] === "*" && sql[i + 1] === "/")) i += 1;
      i = Math.min(n, i + 2);
      continue;
    }

    // ${name}
    if (ch === "$" && next === "{") {
      let j = i + 2;
      if (j < n && isIdentStart(sql[j])) {
        j += 1;
        while (j < n && isIdentPart(sql[j])) j += 1;
        if (sql[j] === "}") {
          const name = sql.slice(i + 2, j);
          addNamed(i, j + 1, name, sql.slice(i, j + 1));
          i = j + 1;
          continue;
        }
      }
    }

    // #{name}
    if (ch === "#" && next === "{") {
      let j = i + 2;
      if (j < n && isIdentStart(sql[j])) {
        j += 1;
        while (j < n && isIdentPart(sql[j])) j += 1;
        if (sql[j] === "}") {
          const name = sql.slice(i + 2, j);
          addNamed(i, j + 1, name, sql.slice(i, j + 1));
          i = j + 1;
          continue;
        }
      }
    }

    // PostgreSQL dollar-quoted 字符串 $tag$...$tag$
    if (ch === "$") {
      const m = /^\$([A-Za-z_][A-Za-z0-9_]*)?\$/.exec(sql.slice(i));
      if (m) {
        const tag = m[0];
        const close = sql.indexOf(tag, i + tag.length);
        if (close >= 0) {
          i = close + tag.length;
          continue;
        }
      }
    }

    // :name（跳过 :: 类型转换）
    if (ch === ":" && next !== ":" && (i === 0 || sql[i - 1] !== ":")) {
      if (next && isIdentStart(next)) {
        let j = i + 2;
        while (j < n && isIdentPart(sql[j])) j += 1;
        const name = sql.slice(i + 1, j);
        addNamed(i, j, name, sql.slice(i, j));
        i = j;
        continue;
      }
    }

    // ? 位置参数
    if (ch === "?") {
      positional += 1;
      const key = `?${positional}`;
      out.push({
        start: i,
        end: i + 1,
        param: {
          key,
          token: "?",
          label: `参数 ${positional}`,
          style: "positional",
        },
      });
      i += 1;
      continue;
    }

    i += 1;
  }
  return out;
}

/** 提取 SQL 中不重复的参数（命名参数同名合并，? 按出现次序各自独立）。 */
export function extractSqlParams(sql: string): SqlParam[] {
  const seen = new Set<string>();
  const out: SqlParam[] = [];
  for (const occ of scanOccurrences(sql)) {
    if (seen.has(occ.param.key)) continue;
    seen.add(occ.param.key);
    out.push(occ.param);
  }
  return out;
}

/** 用用户输入的原文本替换占位符；未提供的参数替换为空字符串。 */
export function substituteSqlParams(sql: string, values: Record<string, string>): string {
  const occurrences = scanOccurrences(sql);
  if (occurrences.length === 0) return sql;
  let out = "";
  let cursor = 0;
  for (const occ of occurrences) {
    out += sql.slice(cursor, occ.start);
    out += values[occ.param.key] ?? "";
    cursor = occ.end;
  }
  out += sql.slice(cursor);
  return out;
}