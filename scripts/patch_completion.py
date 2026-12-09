# -*- coding: utf-8 -*-
"""SQL 智能补全：schema 感知 + 列名缓存 + . 触发。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

# ---------- 1) 表元数据（带 schema / db），替换纯名字列表 ----------
s = s.replace(
    "  const [tableNames, setTableNames] = useState<string[]>([]);",
    "  // 表元数据（带 schema / db），供智能补全使用\n"
    "  interface TableHint {\n"
    "    name: string;\n"
    "    schema: string;\n"
    "    db: string;\n"
    "  }\n"
    "  const [tableHints, setTableHints] = useState<TableHint[]>([]);\n"
    "  const tableHintsRef = useRef<TableHint[]>([]);\n"
    "  tableHintsRef.current = tableHints;\n"
    "  // 列名缓存：schema.table -> 列清单\n"
    "  const columnCacheRef = useRef<Map<string, { name: string; dataType: string }[]>>(new Map());",
    1,
)

# ---------- 2) 加载表元数据 ----------
OLD_LOAD = '''      const targets = dbs.length ? dbs : [""];
      const lists = await Promise.all(
        targets.map((db) =>
          listTables(connId, db)
            .then((ts) => ts.map((t) => t.name))
            .catch(() => [] as string[])
        )
      );
      setTableNames([...new Set(lists.flat())]);'''
NEW_LOAD = '''      const targets = dbs.length ? dbs : [""];
      const lists = await Promise.all(
        targets.map((db) =>
          listTables(connId, db)
            .then((ts) =>
              ts.map((t) => ({ name: t.name, schema: t.schema || db, db }))
            )
            .catch(() => [] as TableHint[])
        )
      );
      // 同名表可能存在于不同 schema，按 schema.name 去重
      const seen = new Set<string>();
      const hints: TableHint[] = [];
      for (const t of lists.flat()) {
        const k = `${t.schema}.${t.name}`;
        if (seen.has(k)) continue;
        seen.add(k);
        hints.push(t);
      }
      setTableHints(hints);'''
assert OLD_LOAD in s, "加载逻辑未匹配"
s = s.replace(OLD_LOAD, NEW_LOAD, 1)

# ---------- 3) 重写补全 Provider ----------
START = "  const handleEditorMount: OnMount = (editor, monaco) => {"
END = "  const active = results[activeResult];"
i, j = s.index(START), s.index(END)

NEW_PROVIDER = '''  const handleEditorMount: OnMount = (editor, monaco) => {
    editorRef.current = editor;

    monaco.languages.registerCompletionItemProvider("sql", {
      // 输入 . 或空格后主动弹出（默认只在输入字母时弹）
      triggerCharacters: [".", " "],
      provideCompletionItems: async (model: any, position: any) => {
        const word = model.getWordUntilPosition(position);
        const range = new monaco.Range(
          position.lineNumber,
          word.startColumn,
          position.lineNumber,
          word.endColumn
        );

        const textBefore = model.getValueInRange({
          startLineNumber: 1,
          startColumn: 1,
          endLineNumber: position.lineNumber,
          endColumn: position.column,
        });

        const hints = tableHintsRef.current;
        const schemas = Array.from(new Set(hints.map((h) => h.schema)));
        // 支持 a.b. 形式（schema.table.）
        const tail = textBefore.match(/([\\w$"]+)\\s*\\.\\s*([\\w$"]*)\\s*\\.?\\s*$/);

        // ---- 场景 1：`xxx.` 或 `schema.table.` ----
        if (tail) {
          const [, first, second] = tail;
          const isDotted = /\\.\\s*$/.test(tail[0]) && second !== undefined && tail[0].includes(first + "." + second);
          const cleanFirst = first.replace(/"/g, "");

          // 1a) schema.table. → 补列
          const asSchema = schemas.includes(cleanFirst);
          if (asSchema && second) {
            const cols = await loadColumns(cleanFirst, second.replace(/"/g, ""));
            return {
              suggestions: cols.map((c) => ({
                label: c.name,
                kind: monaco.languages.CompletionItemKind.Field,
                insertText: c.name,
                range,
                detail: c.dataType,
                sortText: `0_${c.name}`,
              })),
            };
          }

          // 1b) schema. → 补该 schema 下的表
          if (asSchema) {
            const inSchema = hints.filter((h) => h.schema === cleanFirst);
            if (inSchema.length) {
              return {
                suggestions: inSchema.map((t) => ({
                  label: t.name,
                  kind: monaco.languages.CompletionItemKind.Class,
                  insertText: t.name,
                  range,
                  detail: `表 · ${t.schema}`,
                  sortText: `0_${t.name}`,
                })),
              };
            }
          }

          // 1c) 表名. → 补列（schema 未知时按 public 兜底）
          const tbl = hints.find((h) => h.name === cleanFirst);
          if (tbl) {
            const cols = await loadColumns(tbl.schema, tbl.name);
            return {
              suggestions: cols.map((c) => ({
                label: c.name,
                kind: monaco.languages.CompletionItemKind.Field,
                insertText: c.name,
                range,
                detail: c.dataType,
                sortText: `0_${c.name}`,
              })),
            };
          }
          void isDotted;
        }

        const tableSuggestions = hints.map((t) => ({
          label: t.name,
          kind: monaco.languages.CompletionItemKind.Class,
          insertText: t.name,
          range,
          detail: `表 · ${t.schema}`,
          filterText: t.name,
          sortText: `0_${t.name}`,
        }));

        const schemaSuggestions = schemas.map((s2) => ({
          label: s2,
          kind: monaco.languages.CompletionItemKind.Module,
          insertText: s2 + ".",
          range,
          detail: "模式",
          sortText: `0_${s2}`,
        }));

        // FROM / JOIN / UPDATE / INTO / TABLE 之后：表名 + 模式
        if (/(?:from|join|update|into|table)\\s+[\\w`"]*$/i.test(textBefore)) {
          return { suggestions: [...tableSuggestions, ...schemaSuggestions] };
        }

        // 其他位置：模式 > 表 > 关键字
        return {
          suggestions: [
            ...schemaSuggestions,
            ...tableSuggestions,
            ...SQL_KEYWORDS.map((k) => ({
              label: k,
              kind: monaco.languages.CompletionItemKind.Keyword,
              insertText: k,
              range,
              sortText: `1_${k}`,
            })),
          ],
        };
      },
    });
  };

  /** 读取列信息（带缓存，避免每次按键都请求） */
  const loadColumns = async (schema: string, table: string) => {
    const key = `${schema}.${table}`;
    const cached = columnCacheRef.current.get(key);
    if (cached) return cached;
    const cols = await listColumns(connId || "", schema, table).catch(() => []);
    const simple = cols.map((c) => ({ name: c.name, dataType: c.dataType }));
    columnCacheRef.current.set(key, simple);
    return simple;
  };

'''

s = s[:i] + NEW_PROVIDER + s[j:]

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
