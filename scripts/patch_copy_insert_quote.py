# -*- coding: utf-8 -*-
"""修复 copyInsert 硬编码反引号（PG 不认）。"""
import io

# ---------- 1) TableDataGrid ----------
P1 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDataGrid.tsx"
s = io.open(P1, encoding="utf-8").read()

# 1a) props 加 connType
s = s.replace(
    "  connId: string;\n  schema: string;\n  table: string;",
    "  connId: string;\n  /** 连接类型：mysql 用反引号，其余用双引号 */\n  connType?: string;\n  schema: string;\n  table: string;",
    1,
)

# 1b) 解构
s = s.replace(
    "  connId,\n  schema,\n  table,",
    "  connId,\n  connType,\n  schema,\n  table,",
    1,
)

# 1c) copyInsert 用正确引号
old = '''    const cols = data.columns.map((c) => c.name).join(", ");
    const lines = Array.from(selectedRows).map((idx) => {
      const row = data.rows[idx];
      const vals = row.map(sqlVal).join(", ");
      return `INSERT INTO \\`${table}\\` (${cols}) VALUES (${vals});`;
    });'''
new = '''    // 标识符引用按方言：MySQL 反引号，PG / 达梦 双引号
    const qi = (n: string) => (connType === "mysql" ? `\\`${n}\\`` : `"${n}"`);
    const target = schema ? `${qi(schema)}.${qi(table)}` : qi(table);
    const cols = data.columns.map((c) => qi(c.name)).join(", ");
    const lines = Array.from(selectedRows).map((idx) => {
      const row = data.rows[idx];
      const vals = row.map(sqlVal).join(", ");
      return `INSERT INTO ${target} (${cols}) VALUES (${vals});`;
    });'''
if old in s:
    s = s.replace(old, new, 1)
    print("copyInsert patched")
else:
    # 兜底：直接替换反引号模板
    s = s.replace(
        "return `INSERT INTO \\`${table}\\` (${cols}) VALUES (${vals});`;",
        "return `INSERT INTO ${target} (${cols}) VALUES (${vals});`;",
        1,
    )
    print("copyInsert fallback")

io.open(P1, "w", encoding="utf-8").write(s)

# ---------- 2) index.tsx 传 connType ----------
P2 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    "                  <TableDataGrid\n                    connId={connId}",
    "                  <TableDataGrid\n                    connId={connId}\n                    connType={conn?.type}",
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
