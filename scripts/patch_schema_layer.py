# -*- coding: utf-8 -*-
"""左侧树加「模式（schema）」层：库 → 模式 → 表/视图/函数。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) DbState 加 schemas + expandedSchemas
s = s.replace(
    """interface DbState {
  tables: TableMeta[];
  views: TableMeta[];
  procedures: ProcedureMeta[];
  tablesState: Record<string, TableState>;
  loading: boolean;
  loaded: boolean;
}""",
    """interface DbState {
  /** 该库下的模式（PG 多 schema；MySQL 为空 → 不做模式分组） */
  schemas: string[];
  tables: TableMeta[];
  views: TableMeta[];
  procedures: ProcedureMeta[];
  tablesState: Record<string, TableState>;
  loading: boolean;
  loaded: boolean;
}""",
    1,
)
s = s.replace(
    """const emptyDbState = (): DbState => ({
  tables: [],""",
    """const emptyDbState = (): DbState => ({
  schemas: [],
  tables: [],""",
    1,
)

# 2) loadDb 同时加载 schemas
s = s.replace(
    """    const [tables, views, procedures] = await Promise.all([
      listTables(connId, db).catch(() => [] as TableMeta[]),
      listViews(connId, db).catch(() => [] as TableMeta[]),
      listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
    ]);""",
    """    const [schemas, tables, views, procedures] = await Promise.all([
      listSchemas(connId, db).catch(() => [] as string[]),
      listTables(connId, db).catch(() => [] as TableMeta[]),
      listViews(connId, db).catch(() => [] as TableMeta[]),
      listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
    ]);""",
    1,
)
s = s.replace(
    """      [db]: {
        tables: tables ?? [],""",
    """      [db]: {
        schemas: schemas ?? [],
        tables: tables ?? [],""",
    1,
)

# 3) 记录模式展开状态
s = s.replace(
    "  const [expandedDb, setExpandedDb] = useState<Record<string, boolean>>({});",
    "  const [expandedDb, setExpandedDb] = useState<Record<string, boolean>>({});\n"
    "  /** 模式展开状态，key = `${db}.${schema}` */\n"
    "  const [expandedSchema, setExpandedSchema] = useState<Record<string, boolean>>({});",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
