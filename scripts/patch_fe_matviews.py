# -*- coding: utf-8 -*-
"""前端：物化视图 API + 树分组 + 函数命名按方言。"""
import io

# ---------- 1) api/database.ts ----------
P1 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s1 = io.open(P1, encoding="utf-8").read()
if "listMatviews" not in s1:
    s1 = s1.replace(
        "export async function listViews(",
        """export async function listMatviews(id: string, schema?: string): Promise<TableMeta[]> {
  const { data } = await http.get<TableMeta[]>(`/database/${id}/matviews`, {
    params: schema ? { schema } : undefined,
  });
  return data;
}

export async function listViews(""",
        1,
    )
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- 2) SchemaTree ----------
P2 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s2 = io.open(P2, encoding="utf-8").read()

# 2a) DbState 加 matviews
s2 = s2.replace(
    """  tables: TableMeta[];
  views: TableMeta[];
  procedures: ProcedureMeta[];""",
    """  tables: TableMeta[];
  views: TableMeta[];
  /** 物化视图（PG） */
  matviews: TableMeta[];
  procedures: ProcedureMeta[];""",
    1,
)
s2 = s2.replace(
    """  schemas: [],
  tables: [],""",
    """  schemas: [],
  tables: [],
  matviews: [],""",
    1,
)
s2 = s2.replace(
    """        schemas: s[db]?.schemas ?? [],
        tables: tables ?? [],""",
    """        schemas: s[db]?.schemas ?? [],
        tables: tables ?? [],
        matviews: s[db]?.matviews ?? [],""",
    1,
)

# 2b) loadDb 加载 matviews
s2 = s2.replace(
    """    const [schemas, tables, views, procedures] = await Promise.all([
      listSchemas(connId, db).catch(() => [] as string[]),
      listTables(connId, db).catch(() => [] as TableMeta[]),
      listViews(connId, db).catch(() => [] as TableMeta[]),
      listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
    ]);""",
    """    const [schemas, tables, views, matviews, procedures] = await Promise.all([
      listSchemas(connId, db).catch(() => [] as string[]),
      listTables(connId, db).catch(() => [] as TableMeta[]),
      listViews(connId, db).catch(() => [] as TableMeta[]),
      listMatviews(connId, db).catch(() => [] as TableMeta[]),
      listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
    ]);""",
    1,
)
s2 = s2.replace(
    """        tables: tables ?? [],
        views: views ?? [],
        procedures: procedures ?? [],
        tablesState: s[db]?.tablesState ?? {},""",
    """        schemas: schemas ?? [],
        tables: tables ?? [],
        views: views ?? [],
        matviews: matviews ?? [],
        procedures: procedures ?? [],
        tablesState: s[db]?.tablesState ?? {},""",
    1,
)

# 2c) 导入
s2 = s2.replace(
    "  listViews,",
    "  listViews,\n  listMatviews,",
    1,
)

# 2d) 存储过程 → 按方言命名
s2 = s2.replace(
    'label="存储过程"',
    'label={isMySQL ? "存储过程" : "函数"}',
    1,
)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
