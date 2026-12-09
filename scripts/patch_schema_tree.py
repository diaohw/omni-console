# -*- coding: utf-8 -*-
"""模式改为可展开树节点：抽出分组渲染，模式节点内嵌套。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
lines = io.open(P, encoding="utf-8").read().split("\n")

# 定位分组 JSX：从 "                          <Group\n                            label=\"表\"" 到 "</></>" 前一行
start = None
end = None
for i, ln in enumerate(lines):
    if start is None and 'label="表"' in ln:
        start = i - 1  # 上一行是 <Group
    if start is not None and ln.strip() == "</>" and i > start:
        # 找该 </> 之后紧跟的 ")}"
        end = i
        break

assert start is not None and end is not None, f"未定位到分组区间: {start} {end}"
block = lines[start:end]
print(f"抽出 {len(block)} 行（{start+1}-{end}）")

# 替换 bySchema(db, X) -> filterBy(X, schema)
import re
body = "\n".join(block)
body = re.sub(r"bySchema\(db, ([^)]+)\)", r"filterBy(\1, schema)", body)

# 缩进 +2（放进函数返回）
body = "\n".join(("  " + ln) if ln.strip() else ln for ln in body.split("\n"))

FUNC = f"""  /** 渲染「表 / 视图 / 实体化视图 / 函数」四组；schema 非空时只显示该模式 */
  const renderGroups = (db: string, st: DbState, schema?: string) => (
{body}
  );

  /** 按模式过滤 */
  const filterBy = <T,>(list: T[], schema?: string): T[] => {{
    if (!schema) return list;
    return list.filter((x) => ((x as {{ schema?: string }}).schema || "") === schema);
  }};
"""

# 1) 用函数调用替换原分组块
lines[start:end] = ["                      {st?.loaded && renderGroups(db, st, schemaFilter[db])}"]

out = "\n".join(lines)

# 2) 插入函数定义（放在 withSchema 之后）
out = out.replace(
    """  const isMySQL = conn?.type === "mysql";""",
    FUNC + """
  const isMySQL = conn?.type === "mysql";""",
    1,
)

# 3) 移除旧的 bySchema 定义（若还在）
out = re.sub(
    r"  /\*\* 按当前库选中的模式过滤对象（未选 = 显示全部） \*/\n  const bySchema = .*?\n  \};\n\n",
    "",
    out,
    flags=re.S,
)

io.open(P, "w", encoding="utf-8").write(out)
print("done")
