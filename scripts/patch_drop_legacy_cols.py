# -*- coding: utf-8 -*-
"""迁移时清理 ddl_history 的废弃列（ok / error / backup_path），放在回填之后。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P, encoding="utf-8").read()

ANCHOR = '\t_, _ = s.Exec("UPDATE ddl_history SET result = \'failed\' WHERE result = \'\'")\n'
DROP = (
    '\t// 清理历史遗留列（已合并为 result / 不再落盘备份路径）；已删过则报错忽略\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN IF EXISTS ok")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN IF EXISTS error")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN IF EXISTS backup_path")\n'
)

n = s.count(ANCHOR)
s = s.replace(ANCHOR, ANCHOR + DROP)
io.open(P, "w", encoding="utf-8").write(s)
print("anchors:", n)
