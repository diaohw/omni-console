"""18001 database-override path (admin conn, database=<fixture>) same 100k query, 3 reps.
Diagnostic for the 18000 vs 18001 same-SQL gap (does database override itself cost?)."""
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
SQL = "SELECT id, label, payload, created_at, amount FROM perf_rows ORDER BY id"
s = RawSession("localhost", 18001, timeout=120)
out = []
for i in range(3):
    t0 = time.perf_counter()
    st, body = s.request("POST", f"/api/database/{FIX['admin_conn_id']}/query", {"sql": SQL, "limit": 0, "database": FIX["db"]})
    ms = (time.perf_counter() - t0) * 1000
    j = json.loads(body)
    rec = {"rep": i, "status": st, "ms": round(ms, 1), "bytes": len(body), "rowCount": j.get("rowCount"),
           "server_elapsedMs": j.get("elapsedMs")}
    out.append(rec)
    print(rec, flush=True)
s.close()
(OUT / "summary_18001_same_query_admin.json").write_text(json.dumps({
    "generated_at": datetime.now().astimezone().isoformat(timespec="seconds"), "rows": out}, ensure_ascii=False, indent=2), encoding="utf-8")
print("wrote")
