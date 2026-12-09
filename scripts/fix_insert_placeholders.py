# -*- coding: utf-8 -*-
"""修复 INSERT 占位符数量（13 -> 12），并补 SQLite 的 result 迁移。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P, encoding="utf-8").read()

OLD = '''	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,result,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,'''
NEW = '''	_, err := s.Exec(`INSERT INTO ddl_history
(ts,"user",conn_id,conn_name,database_name,schema_name,table_name,action,before_ddl,statements,result,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,'''
assert OLD in s, "INSERT 未匹配"
s = s.replace(OLD, NEW, 1)

# SQLite 迁移补 result
OLD2 = '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT \'\'")\n'
NEW2 = ('\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT \'\'")\n'
        '\t_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT \'\'")\n')
n2 = s.count(OLD2)
s = s.replace(OLD2, NEW2)

io.open(P, "w", encoding="utf-8").write(s)
print("ok, migrate patched:", n2)
