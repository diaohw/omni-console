import json, time, requests

s = requests.Session()
B = "http://127.0.0.1:18000"
PG = "bc4515bed4bf6c3993a1b987ba39f403"
MY = "25b1a3371df6b96c40b29afffdd89c4b"
RD = "2b038258fdfc956be0068eed4b00906a"

cands = [
    ("GET", "/api/auth/audits", None),
    ("GET", f"/api/database/{PG}/databases", None),
    ("GET", f"/api/database/{PG}/tables?database=postgres", None),
    ("GET", f"/api/database/{PG}/stats", None),
    ("GET", f"/api/database/{MY}/databases", None),
    ("GET", f"/api/redis/{RD}/databases", None),
    ("GET", f"/api/redis/{RD}/info", None),
    ("GET", "/api/connections/health", None),
    ("GET", "/api/connections/health?force=1", None),
    ("POST", f"/api/database/{PG}/query", {"sql": "SELECT 1 AS one", "limit": 10}),
    ("POST", f"/api/database/{MY}/query", {"sql": "SELECT 1 AS one", "limit": 10}),
]
for method, p, body in cands:
    t0 = time.perf_counter()
    try:
        r = s.request(method, B + p, json=body, timeout=60)
        dt = (time.perf_counter() - t0) * 1000
        print(f"{method} {p[:70]:70s} -> {r.status_code} {dt:8.1f}ms {len(r.content):9d}B  {r.text[:180]!r}")
    except Exception as e:
        print(method, p, "ERR", e)
