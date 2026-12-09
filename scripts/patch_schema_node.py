# -*- coding: utf-8 -*-
"""模式从「标签」改为「可展开树节点」。"""
import io
import re

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) 状态：模式节点展开
s = s.replace(
    "  /** 每个库当前选中的模式（多 schema 时用于切换） */\n  const [schemaFilter, setSchemaFilter] = useState<Record<string, string>>({});",
    "  /** 模式节点展开状态，key = `${db}.${schema}` */\n  const [expandedSchema, setExpandedSchema] = useState<Record<string, boolean>>({});",
    1,
)

# 2) 替换「模式标签 + 分组」整块
START = "                      {/* 多模式（PG）：切换当前模式，下方分组按此过滤 */}"
idx = s.index(START)
END_MARK = "                      {st?.loaded && renderObjectGroups(db, st, schemaFilter[db])}"
endidx = s.index(END_MARK) + len(END_MARK)

NEW = """                      {(!st || st.loading) && (
                        <p className="px-2 py-1.5 text-xs text-content-faint">加载中…</p>
                      )}

                      {st?.loaded &&
                        ((st.schemas?.length ?? 0) > 0 ? (
                          // 库 → 模式（可展开）→ 表/视图/实体化视图/函数
                          st.schemas.map((sch) => {
                            const key = `${db}.${sch}`;
                            const sopen = !!expandedSchema[key] || st.schemas.length === 1;
                            const cnt = st.tables.filter(
                              (t) => (t.schema || db) === sch
                            ).length;
                            return (
                              <div key={sch}>
                                <button
                                  type="button"
                                  onClick={() => {
                                    // 只有一个模式时不允许折叠
                                    if (st.schemas.length === 1) return;
                                    setExpandedSchema((m) => ({ ...m, [key]: !m[key] }));
                                  }}
                                  className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content transition-colors hover:bg-surface-raised"
                                  title={`模式 ${sch}`}
                                >
                                  {sopen ? (
                                    <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                                  ) : (
                                    <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                                  )}
                                  <Layers className="h-4 w-4 shrink-0 text-primary-light" />
                                  <span className="truncate">{sch}</span>
                                  <span className="ml-auto shrink-0 font-mono text-xs text-content-faint">
                                    {cnt}
                                  </span>
                                </button>
                                {sopen && (
                                  <div className="ml-3 border-l border-line-subtle pl-2">
                                    {renderObjectGroups(db, st, sch)}
                                  </div>
                                )}
                              </div>
                            );
                          })
                        ) : (
                          // MySQL 等无模式概念：对象直接挂在库下
                          renderObjectGroups(db, st)
                        ))}"""

s = s[:idx] + NEW + s[endidx:]

# 3) filterBy 用 schema 精确匹配
s = s.replace(
    'return list.filter((x) => ((x as { schema?: string }).schema || "") === schema);',
    'return list.filter((x) => ((x as { schema?: string }).schema || "") === schema);',
    1,
)

# 4) 导入 Layers
if "Layers," not in s:
    s = re.sub(r"(import \{\n)", r"\1  Layers,\n", s, count=1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
