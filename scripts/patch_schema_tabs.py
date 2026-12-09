# -*- coding: utf-8 -*-
"""多 schema 库：顶部模式切换 + 各分组按当前模式过滤。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 状态：每个库当前选中的模式
s = s.replace(
    "  /** 模式展开状态，key = `${db}.${schema}` */\n  const [expandedSchema, setExpandedSchema] = useState<Record<string, boolean>>({});",
    "  /** 每个库当前选中的模式（多 schema 时用于切换） */\n  const [schemaFilter, setSchemaFilter] = useState<Record<string, string>>({});",
    1,
)

# 2) 过滤辅助
s = s.replace(
    """  /** 多模式库（PG）里给对象名加 schema 前缀，避免同名混淆 */
  const withSchema = (db: string, schema: string | undefined) => {
    const multi = (dbState[db]?.schemas?.length ?? 0) > 1;
    return multi && schema ? `${schema}.` : "";
  };""",
    """  /** 多模式库（PG）里给对象名加 schema 前缀，避免同名混淆 */
  const withSchema = (db: string, schema: string | undefined) => {
    const multi = (dbState[db]?.schemas?.length ?? 0) > 1;
    return multi && schema ? `${schema}.` : "";
  };

  /** 按当前库选中的模式过滤对象（未选 = 显示全部） */
  const bySchema = <T extends { schema?: string }>(db: string, list: T[]): T[] => {
    const f = schemaFilter[db];
    if (!f) return list;
    return list.filter((x) => (x.schema || db) === f);
  };""",
    1,
)

# 3) 库展开区：多 schema 时插入模式切换
OLD = """                  {open && (
                    <div className="ml-3 border-l border-line-subtle pl-2">
                      {(!st || st.loading) && (
                        <p className="px-2 py-1.5 text-xs text-content-faint">加载中…</p>
                      )}"""
NEW = """                  {open && (
                    <div className="ml-3 border-l border-line-subtle pl-2">
                      {/* 多模式（PG）：切换当前模式，下方分组按此过滤 */}
                      {(st?.schemas?.length ?? 0) > 1 && (
                        <div className="flex flex-wrap items-center gap-1 px-1 py-1">
                          {st!.schemas.map((sch) => {
                            const on = (schemaFilter[db] ?? "") === sch;
                            return (
                              <button
                                key={sch}
                                type="button"
                                onClick={() =>
                                  setSchemaFilter((f) => ({
                                    ...f,
                                    [db]: f[db] === sch ? "" : sch,
                                  }))
                                }
                                className={`cursor-pointer rounded px-1.5 py-0.5 text-[11px] transition-colors ${
                                  on
                                    ? "bg-primary text-white"
                                    : "bg-surface-raised text-content-secondary hover:text-content"
                                }`}
                                title={on ? "点击取消筛选" : `只看 ${sch}`}
                              >
                                {sch}
                              </button>
                            );
                          })}
                        </div>
                      )}

                      {(!st || st.loading) && (
                        <p className="px-2 py-1.5 text-xs text-content-faint">加载中…</p>
                      )}"""
assert OLD in s, "库展开锚点未匹配"
s = s.replace(OLD, NEW, 1)

# 4) 各分组用过滤后的列表
s = s.replace("count={st.tables.length}", "count={bySchema(db, st.tables).length}", 1)
s = s.replace("{st.tables.map((t) => {", "{bySchema(db, st.tables).map((t) => {", 1)
s = s.replace("count={st.views.length}", "count={bySchema(db, st.views).length}", 1)
s = s.replace("{st.views.map((v) => (", "{bySchema(db, st.views).map((v) => (", 1)
s = s.replace("count={st.matviews.length}", "count={bySchema(db, st.matviews).length}", 1)
s = s.replace("{st.matviews.map((v) => (", "{bySchema(db, st.matviews).map((v) => (", 1)
s = s.replace("count={st.procedures.length}", "count={bySchema(db, st.procedures).length}", 1)
s = s.replace("{st.procedures.map(", "{bySchema(db, st.procedures).map(", 1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
