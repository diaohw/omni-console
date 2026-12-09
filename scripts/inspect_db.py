import sqlite3

DB = r"E:\Workspace\omni-console\omni-console.db"
c = sqlite3.connect(DB)

print("=== 表列表 ===")
for r in c.execute("SELECT name FROM sqlite_master WHERE type='table' ORDER BY name"):
    print(" ", r[0])

print("\n=== connection 表列 ===")
for r in c.execute("PRAGMA table_info(connection)"):
    print(f"  {r[1]:14} {r[2]:9} notnull={r[3]} default={r[4]}")

print("\n=== 各类型连接数 ===")
for r in c.execute("SELECT type, COUNT(*) FROM connection GROUP BY type ORDER BY type"):
    print(f"  {r[0]:14} {r[1]}")

print("\n=== 连接示例（脱敏，不含密码）===")
sql = ("SELECT name, type, host, port, user, database, group_name, "
       "tags_json, extra_json, ssh_host, ssh_port, ssh_user FROM connection")
for r in c.execute(sql):
    print(f"  {r[1]:12} name={r[0]} addr={r[2]}:{r[3]} user={r[4]} db={r[5]} "
          f"group={r[6]} tags={r[7]} extra={r[8]} ssh={r[9] or '-'}:{r[10] or '-'}/{r[11] or '-'}")
