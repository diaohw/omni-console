"""18000 read-only large-result probe (100k rows, 18.9MB-class JSON), 3 reps.

SQL is generate_series only (no table writes). Runs alongside other teams' tests;
kept short (3 requests). Compares with 18001 fixture query of similar size.
"""
from __future__ import annotations

import json
import time
from datetime import datetime
from pathlib import Path

from raw_http import RawSession

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
OUT = ROOT / "docs/qa/acceptance-2026-12-24/performance"
PG = "bc4515bed4bf6c3993a1b987ba39f403"
SQL = ("SELECT g AS id, md5(g::text) AS hash, repeat('x', 80) AS payload, "
       "now() AS created_at, (g * 1.25)::numeric(12,2) AS amount "
       "FROM generate_series(1, 100000) g")

s = RawSession("127.0.0.1", 18000, timeout=120)
st, body = s.request("GET", "/healthz")
print("healthz", st, body[:30], flush=True)
rows = []
for i in range(3):
    t0 = time.perf_counter()
    st, body = s.request("POST", f"/api/database/{PG}/query", {"sql": SQL, "limit": 0})
    ms = (time.perf_counter() - t0) * 1000
    j = json.loads(body)
    rec = {"rep": i, "status": st, "ms": round(ms, 1), "bytes": len(body),
           "rowCount": j.get("rowCount"), "server_elapsedMs": j.get("elapsedMs"),
           "first_cols": [c.get("name") for c in j.get("columns", [])][:5],
           "at": datetime.now().astimezone().isoformat(timespec="seconds")}
    rows.append(rec)
    print(rec, flush=True)
    time.sleep(0.3)
s.close()
(OUT / "summary_18000_large_probe.json").write_text(json.dumps({
    "generated_at": datetime.now().astimezone().isoformat(timespec="seconds"),
    "sql": SQL, "rows": rows}, ensure_ascii=False, indent=2), encoding="utf-8")
print("wrote summary_18000_large_probe.json")
