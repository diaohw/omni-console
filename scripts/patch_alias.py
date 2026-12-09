# -*- coding: utf-8 -*-
"""补全支持表别名：FROM/JOIN t [AS] a → a. 补该表的列。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 在 hints 之后插入别名解析
OLD = """        const hints = tableHintsRef.current;
        const schemas = Array.from(new Set(hints.map((h) => h.schema)));"""
NEW = """        const hints = tableHintsRef.current;
        const schemas = Array.from(new Set(hints.map((h) => h.schema)));

        // ---- 解析表别名：FROM/JOIN <表> [AS] <别名> ----
        const aliasMap = new Map<string, TableHint>();
        const kwSet = new Set(SQL_KEYWORDS.map((k) => k.toLowerCase()));
        const aliasRe =
          /(?:from|join)\\s+("?[\\w$]+"?(?:\\s*\\.\\s*"?[\\w$]+"?)?)(?:\\s+(?:as\\s+)?("?[\\w$]+"?))?/gi;
        let am: RegExpExecArray | null;
        while ((am = aliasRe.exec(textBefore))) {
          const full = am[1].replace(/"/g, "");
          const aliasRaw = (am[2] ?? "").replace(/"/g, "").toLowerCase();
          const parts = full.split(".").map((x) => x.trim()).filter(Boolean);
          const tblName = parts[parts.length - 1] ?? "";
          const sch = parts.length > 1 ? parts[0] : "";
          const hit =
            hints.find((h) => h.name === tblName && (!sch || h.schema === sch)) ??
            hints.find((h) => h.name === tblName);
          if (!hit) continue;
          // 表名本身可直接点出列
          aliasMap.set(tblName.toLowerCase(), hit);
          if (aliasRaw && !kwSet.has(aliasRaw)) {
            aliasMap.set(aliasRaw, hit);
          }
        }"""
assert OLD in s, "hints 段未匹配"
s = s.replace(OLD, NEW, 1)

# 2) tail 分支：先查别名（优先级最高）
OLD2 = """          // 1a) schema.table. → 补列
          const asSchema = schemas.includes(cleanFirst);"""
NEW2 = """          // 1a-0) 别名 / 表名 → 优先补该表的列（覆盖 schema 同名冲突场景）
          const aliased = aliasMap.get(cleanFirst.toLowerCase());
          if (aliased) {
            const cols = await loadColumns(aliased.schema, aliased.name);
            return {
              suggestions: cols.map((c) => ({
                label: c.name,
                kind: monaco.languages.CompletionItemKind.Field,
                insertText: c.name,
                range,
                detail: `${c.dataType} · ${aliased.schema}.${aliased.name}`,
                sortText: `0_${c.name}`,
              })),
            };
          }

          // 1a) schema.table. → 补列
          const asSchema = schemas.includes(cleanFirst);"""
assert OLD2 in s, "tail 段未匹配"
s = s.replace(OLD2, NEW2, 1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
