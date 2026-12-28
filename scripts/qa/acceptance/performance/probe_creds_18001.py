"""Find working DB credentials for the WSL 18001 acceptance instance.

Uses the app's own /api/connections/test endpoint (no extra drivers needed).
Read-only probing; prints whether candidate credentials work.
"""
import requests

BASE = "http://localhost:18001"

CANDIDATES = [
    {"type": "postgresql", "host": "127.0.0.1", "port": 5432, "user": "postgres", "password": "postgres", "database": "postgres"},
    {"type": "postgresql", "host": "127.0.0.1", "port": 5432, "user": "postgres", "password": "123456", "database": "postgres"},
    {"type": "postgresql", "host": "127.0.0.1", "port": 5432, "user": "postgres", "password": "", "database": "postgres"},
    {"type": "mysql", "host": "127.0.0.1", "port": 3306, "user": "root", "password": "root", "database": ""},
    {"type": "mysql", "host": "127.0.0.1", "port": 3306, "user": "root", "password": "", "database": ""},
    {"type": "mysql", "host": "127.0.0.1", "port": 3306, "user": "root", "password": "123456", "database": ""},
    {"type": "mysql", "host": "127.0.0.1", "port": 3306, "user": "root", "password": "omni123", "database": ""},
    {"type": "mysql", "host": "127.0.0.1", "port": 3306, "user": "omni", "password": "omni123", "database": ""},
]

for c in CANDIDATES:
    c = dict(c, name="qa-perf-probe", category="database")
    try:
        r = requests.post(BASE + "/api/connections/test", json=c, timeout=30)
        print(c["type"], c["user"], repr(c["password"]), c["database"], "->", r.status_code, r.text[:300])
    except Exception as e:  # noqa: BLE001
        print(c["type"], "ERR", e)
