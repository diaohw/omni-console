"""18000 same-SQL comparison: SELECT from the 18001 fixture table, database override.

The fixture database lives on the same PostgreSQL instance (127.0.0.1:5432) the
18000 PostgreSQL connection points to. Read-only SELECT, 3 reps.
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
FIX = json.loads((OUT / "fixture_18001.json").read_text(encoding="utf-8"))
PG = "bc4515bed4bf6c3993a1b987ba39f403"
SQL = "SELECT id, label, payload, created_at, amount FROM perf_rows ORDER BY id"

s = RawSession("127.0.0.1", 18000, timeout=120)
rows = []
for i in range(3):
    t0 = time.perf_counter()
    st, body = s.request("POST", f"/api/database/{PG}/query", {"sql": SQL, "limit": 0, "database": FIX["db"]})
    ms = (time.perf_counter() - t0) * 1000
    try:
        j = json.loads(body)
    except Exception:  # noqa: BLE001
        j = {}
    rec = {"rep": i, "status": st, "ms": round(ms, 1), "bytes": len(body),
           "rowCount": j.get("rowCount"), "server_elapsedMs": j.get("elapsedMs"),
           "body_head": body[:150].decode("utf-8", "replace") if st != 200 else None}
    rows.append(rec)
    print(rec, flush=True)
    time.sleep(0.3)
s.close()
(OUT / "summary_18000_same_query.json").write_text(json.dumps({
    "generated_at": datetime.now().astimezone().isoformat(timespec="seconds"),
    "db": FIX["db"], "sql": SQL, "rows": rows}, ensure_ascii=False, indent=2), encoding="utf-8")
print("wrote summary_18000_same_query.json")
