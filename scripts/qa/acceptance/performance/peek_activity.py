"""Quick pg_stat_activity peek for 18001 fixture DB (uses admin conn)."""
import json
import sys
from pathlib import Path

from raw_http import RawSession

OUT = Path(__file__).resolve().parents[4] / "docs/qa/acceptance-2026-12-24/performance"
FIX = json.loads((OUT / "fixture_18001.json").read_text(encoding="utf-8"))
s = RawSession("localhost", 18001, timeout=30)
sql = ("SELECT pid, datname, state, wait_event, left(query,80) AS q, "
       "round(extract(epoch from (now()-query_start))::numeric,1) AS age_s "
       f"FROM pg_stat_activity WHERE datname = '{FIX['db']}' ORDER BY pid")
st, body = s.request("POST", f"/api/database/{FIX['admin_conn_id']}/query", {"sql": sql, "limit": 50})
print(st)
j = json.loads(body)
for r in j.get("rows", []):
    print(r)
s.close()
