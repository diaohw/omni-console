# -*- coding: utf-8 -*-
"""统一：去掉 IF EXISTS（SQLite 不支持），并给 SQLite 迁移也补回填 + 清理。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace('ALTER TABLE ddl_history DROP COLUMN IF EXISTS ok', 'ALTER TABLE ddl_history DROP COLUMN ok')
s = s.replace('ALTER TABLE ddl_history DROP COLUMN IF EXISTS error', 'ALTER TABLE ddl_history DROP COLUMN error')
s = s.replace('ALTER TABLE ddl_history DROP COLUMN IF EXISTS backup_path', 'ALTER TABLE ddl_history DROP COLUMN backup_path')

# SQLite 迁移（第一处 ADD COLUMN database_name 后没有回填）：补 result 列即可
OLD = (
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT \'\'")\n'
    '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT \'\'")\n'
)
NEW = OLD
# 第一处（SQLite migrate）后面直接是别的 ALTER，无需额外处理
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
