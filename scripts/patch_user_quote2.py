# -*- coding: utf-8 -*-
"""db_connection 的 INSERT 中 user 列加双引号。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P, encoding="utf-8").read()

OLD = (
    "INSERT INTO db_connection (connection_id,db_type,host,port,user,password_enc,"
    "database,remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at)"
)
NEW = (
    'INSERT INTO db_connection (connection_id,db_type,host,port,"user",password_enc,'
    "database,remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at)"
)
n = s.count(OLD)
s = s.replace(OLD, NEW)

io.open(P, "w", encoding="utf-8").write(s)
print("patched:", n)
