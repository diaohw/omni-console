# -*- coding: utf-8 -*-
"""给 connection 表 INSERT/UPDATE 中的 user 列加双引号（PG 保留字）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P, encoding="utf-8").read()

OLD_INSERT = (
    "INSERT INTO connection (id,name,category,type,host,port,user,password_enc,"
    "database,group_id,group_name,tags_json,extra_json,ssh_host,ssh_port,ssh_user,ssh_pass,"
    "created_at,updated_at)"
)
NEW_INSERT = (
    'INSERT INTO connection (id,name,category,type,host,port,"user",password_enc,'
    "database,group_id,group_name,tags_json,extra_json,ssh_host,ssh_port,ssh_user,ssh_pass,"
    "created_at,updated_at)"
)
n1 = s.count(OLD_INSERT)
s = s.replace(OLD_INSERT, NEW_INSERT)

OLD_UP = "    user=excluded.user, password_enc=excluded.password_enc, database=excluded.database,"
NEW_UP = '    "user"=excluded."user", password_enc=excluded.password_enc, database=excluded.database,'
n2 = s.count(OLD_UP)
s = s.replace(OLD_UP, NEW_UP)

io.open(P, "w", encoding="utf-8").write(s)
print("insert patched:", n1, "update patched:", n2)
