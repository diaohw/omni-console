# -*- coding: utf-8 -*-
"""分页接口支持原始 WHERE 条件。"""
import io

# ---------- 1) sqlexec/table.go ----------
P1 = r"E:\Workspace\omni-console\engine\internal\sqlexec\table.go"
s1 = io.Open if False else io.open(P1, encoding="utf-8")
src = s1.read()

src = src.replace(
    "func (e *Executor) PageTable(ctx context.Context, cfg *conn.ConnConfig, schema, table string, offset, limit int, filters map[string]string) (*TablePage, error) {",
    """// PageTable 分页读取表数据。
// where 为原始条件（WHERE 之后的部分），为空时不加条件。
func (e *Executor) PageTable(ctx context.Context, cfg *conn.ConnConfig, schema, table string, offset, limit int, filters map[string]string, where ...string) (*TablePage, error) {""",
    1,
)

# 在 filters 拼装之后、语句拼装之前插入 where
import re
m = re.search(r"(func \(e \*Executor\) PageTable\(.*?\n\t)(.*?)(\n\tcountSQL|\n\t// 计数)", src, re.S)
if m:
    print("PageTable body 找到，长度", len(m.group(2)))
io.open(P1, "w", encoding="utf-8").write(src)
print("step1 ok")
