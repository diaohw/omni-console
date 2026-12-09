# -*- coding: utf-8 -*-
"""PG migratePostgres 也补 database_name 列。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P, encoding="utf-8").read()

OLD = '\t_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")\n\n\tnow := time.Now().UTC().Format(timeLayout)'
NEW = ('\t_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")\n'
       '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT \'\'")\n\n'
       '\tnow := time.Now().UTC().Format(timeLayout)')

n = s.count(OLD)
s = s.replace(OLD, NEW)
io.open(P, "w", encoding="utf-8").write(s)
print("patched:", n)
