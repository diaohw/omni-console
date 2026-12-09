# -*- coding: utf-8 -*-
"""多 schema 时，在「表 / 视图 / 存储过程」分组内按模式插入分隔标题。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 在 render 内准备分组辅助（插在 isMySQL 定义附近）
s = s.replace(
    "  const isMySQL = conn?.type === \"mysql\";",
    """  /**
   * 按模式把对象分组，供「表 / 视图 / 存储过程」渲染。
   * - 单 schema（或 MySQL）：不分组，直接平铺
   * - 多 schema（PG）：按 schema 分段，各段带小标题
   */
  const groupBySchema = <T extends { name: string; schema?: string }>(
    db: string,
    list: T[]
  ): { schema: string; items: T[] }[] => {
    const multi = (dbState[db]?.schemas?.length ?? 0) > 1;
    if (!multi) return [{ schema: "", items: list }];
    const map = new Map<string, T[]>();
    for (const it of list) {
      const k = it.schema || db;
      const arr = map.get(k) ?? [];
      arr.push(it);
      map.set(k, arr);
    }
    return Array.from(map.entries())
      .sort((a, b) => a[0].localeCompare(b[0]))
      .map(([schema, items]) => ({ schema, items }));
  };

  const SchemaDivider = ({ schema }: { schema: string }) =>
    schema ? (
      <div className="mt-1 flex items-center gap-1 px-2 py-0.5 text-[10px] font-medium uppercase tracking-wide text-content-faint">
        <span className="truncate">{schema}</span>
      </div>
    ) : null;

  const isMySQL = conn?.type === "mysql";""",
    1,
)

# 2) 表：按 schema 分段渲染
OLD_T = """                            {st.tables.map((t) => {
                              const ts = st.tablesState[t.name] ?? {};
                              return (
                                <div
                                  key={t.name}
                                  onContextMenu={(e) => e.stopPropagation()}
                                >"""
NEW_T = """                            {groupBySchema(db, st.tables).map((seg) => (
                              <div key={seg.schema || "_all"}>
                                <SchemaDivider schema={seg.schema} />
                                {seg.items.map((t) => {
                              const ts = st.tablesState[t.name] ?? {};
                              return (
                                <div
                                  key={`${t.schema || db}.${t.name}`}
                                  onContextMenu={(e) => e.stopPropagation()}
                                >"""
assert OLD_T in s, "表渲染未匹配"
s = s.replace(OLD_T, NEW_T, 1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok-part1")
