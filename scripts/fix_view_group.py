# -*- coding: utf-8 -*-
"""修复视图 / 实体化视图分组的包裹与缩进。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# ---- 视图分组：规范整块 ----
OLD_VIEW = """                                                        {caps.supports.view && (
                                                        <Group
                                                          label="视图"
                              count={filterBy(st.views, schema).length}
                              icon={<Eye className="h-4 w-4 text-success" />}
                            >
                              {filterBy(st.views, schema).map((v) => (
                                <button
                                  key={`${v.schema || ""}.${v.name}`}
                                  type="button"
                                  onDoubleClick={() => onSelectTable?.(v.schema || db, v.name)}
                                  className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content transition-colors hover:bg-surface-raised"
                                >
                                  <Eye className="h-4 w-4 shrink-0 text-success" />
                                  <span className="truncate">{v.name}</span>
                                </button>
                              ))}
                            </Group>"""

NEW_VIEW = """                            {caps.supports.view && (
                              <Group
                                label="视图"
                                count={filterBy(st.views, schema).length}
                                icon={<Eye className="h-4 w-4 text-success" />}
                              >
                                {filterBy(st.views, schema).map((v) => (
                                  <button
                                    key={`${v.schema || ""}.${v.name}`}
                                    type="button"
                                    onDoubleClick={() => onSelectTable?.(v.schema || db, v.name)}
                                    className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content transition-colors hover:bg-surface-raised"
                                  >
                                    <Eye className="h-4 w-4 shrink-0 text-success" />
                                    <span className="truncate">{v.name}</span>
                                  </button>
                                ))}
                              </Group>
                            )}"""

if OLD_VIEW in s:
    s = s.replace(OLD_VIEW, NEW_VIEW, 1)
    print("view block fixed")
else:
    print("WARN: view block 未精确匹配")

# ---- 实体化视图：修正开头缩进 ----
s = s.replace(
    "                                                        {caps.supports.matview && (",
    "                            {caps.supports.matview && (",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
