# -*- coding: utf-8 -*-
"""设计器：编辑模式下支持主键增删（生成 ADD/DROP PRIMARY KEY）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
src = io.open(P, encoding="utf-8").read()

# 1) 引入连接类型判断
src = src.replace(
    'import { execDatabase, listColumns, listIndexes, listForeignKeys, listChecks } from "../../api/database";',
    'import { execDatabase, listColumns, listIndexes, listForeignKeys, listChecks } from "../../api/database";\n'
    'import { useConnectionStore } from "../../stores/connectionStore";',
)

# 2) 组件内取方言
src = src.replace(
    "  const { message } = App.useApp();\n",
    "  const { message } = App.useApp();\n"
    '  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));\n'
    '  const isMySQL = conn?.type === "mysql";\n',
    1,
)

# 3) 在 DROP COLUMN 之后追加主键 diff
OLD = """      for (const o of originals) {
        if (!valid.some((c) => c.name === o.name)) alters.push(`DROP COLUMN ${qi(o.name)}`);
      }
      stmts.push(alters.length ? `ALTER TABLE ${qualified}\\n  ${alters.join(",\\n  ")};` : "-- 字段无变更");"""
NEW = """      for (const o of originals) {
        if (!valid.some((c) => c.name === o.name)) alters.push(`DROP COLUMN ${qi(o.name)}`);
      }

      // 主键变更：原主键与新主键集合不同 → 先删后加
      const origPKs = originals
        .filter((c) => c.primaryKey)
        .map((c) => c.name)
        .sort();
      const newPKs = valid
        .filter((c) => c.primaryKey)
        .map((c) => c.name)
        .sort();
      if (origPKs.join(",") !== newPKs.join(",")) {
        if (origPKs.length) {
          alters.push(
            isMySQL
              ? "DROP PRIMARY KEY"
              : `DROP CONSTRAINT ${qi(`${tableName}_pkey`)}`
          );
        }
        if (newPKs.length) {
          alters.push(`ADD PRIMARY KEY (${newPKs.map(qi).join(", ")})`);
        }
      }

      stmts.push(
        alters.length ? `ALTER TABLE ${qualified}\\n  ${alters.join(",\\n  ")};` : "-- 无变更"
      );"""
assert OLD in src, "ALTER 块未匹配"
src = src.replace(OLD, NEW, 1)

# 4) 依赖项补齐
src = src.replace(
    "  }, [columns, qualified, isEdit, originals, indexes, fks, checks]);",
    "  }, [columns, qualified, isEdit, originals, indexes, fks, checks, isMySQL, tableName]);",
)

io.open(P, "w", encoding="utf-8").write(src)
print("ok")
