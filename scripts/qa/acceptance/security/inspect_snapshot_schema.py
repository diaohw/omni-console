import sqlite3, sys, json

db = sys.argv[1] if len(sys.argv) > 1 else "docs/qa/acceptance-2026-12-24/security/raw/omni-cluster-snapshot.db"
c = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
for t in ("connection", "safety_token", "session", "audit", "user_pref", "db_connection"):
    print("TABLE", t, [r[1] for r in c.execute("PRAGMA table_info(" + t + ")")])
    print("COUNT", t, c.execute("select count(*) from " + t).fetchone()[0])
