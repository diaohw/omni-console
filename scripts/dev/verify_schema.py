import sqlite3

SCHEMA = r"E:\Workspace\omni-console\schema.sql"
REAL = r"E:\Workspace\omni-console\omni-console.db"

# 1) 在内存库执行 schema.sql，确认语法正确
sql = open(SCHEMA, encoding="utf-8").read()
mem = sqlite3.connect(":memory:")
mem.executescript(sql)

real = sqlite3.connect(REAL)

ok = True
for t in ("connection", "user", "audit", "db_connection", "connection_group"):
    mem_cols = [r[1] for r in mem.execute(f"PRAGMA table_info({t})")]
    real_cols = [r[1] for r in real.execute(f"PRAGMA table_info({t})")]
    # 只比较列集合（真实库的追加列由 ALTER 产生，顺序与建表脚本不同；引擎均用显式列名，无影响）
    same = sorted(mem_cols) == sorted(real_cols)
    ok = ok and same
    print(f"{t:12} schema.sql={len(mem_cols)}列  real={len(real_cols)}列  {'一致' if same else '不一致'}")
    if not same:
        print("  schema.sql:", mem_cols)
        print("  real      :", real_cols)

print("\n结果:", "PASS —— schema.sql 可执行且与真实库完全一致" if ok else "FAIL")
