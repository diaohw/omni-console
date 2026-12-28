"""18001: measure abandoned-stream idle TTL (code: 3min TTL, 30s sweep).

Starts a 100k-row stream, fetches first chunk + one more chunk, then closes the
HTTP connection WITHOUT DELETE and only watches pg_stat_activity (never touches
the stream) until the backend stops being 'active'. Then GET queryId to prove
it is gone.  Expected expiry: 180-210 s after the last fetch.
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
HOST, PORT = "localhost", 18001
DB = FIX["db"]
CONN = FIX["conn_id"]
ADMIN = FIX["admin_conn_id"]
BIGSQL = "SELECT id, label, payload, created_at, amount FROM perf_rows ORDER BY id"


def activity(s):
    sql = ("SELECT count(*) FILTER (WHERE state='active') AS active, count(*) AS total "
           f"FROM pg_stat_activity WHERE datname = '{DB}' AND pid <> pg_backend_pid()")
    st, body = s.request("POST", f"/api/database/{ADMIN}/query", {"sql": sql, "limit": 5})
    j = json.loads(body)
    cols = [c["name"] for c in j["columns"]]
    return dict(zip(cols, j["rows"][0])) if st == 200 and j["rows"] else {"error": body[:200].decode("utf-8", "replace")}


def main():
    s = RawSession(HOST, PORT, timeout=120)
    st, body = s.request("POST", f"/api/database/{CONN}/query/stream", {"sql": BIGSQL, "chunk": 500})
    j = json.loads(body)
    qid = j["queryId"]
    st2, body2 = s.request("GET", f"/api/database/{CONN}/query/{qid}?max=500")
    j2 = json.loads(body2)
    last_fetch = time.perf_counter()
    out = {"started_at": datetime.now().astimezone().isoformat(timespec="seconds"), "queryId": qid,
           "first_rows": len(j["rows"]), "second_status": st2, "second_rows": len(j2.get("rows", [])),
           "second_fetched": j2.get("fetched"), "second_done": j2.get("done"),
           "poll": []}
    s.close()  # abrupt disconnect; no DELETE
    print("stream abandoned; qid", qid, "fetched", j2.get("fetched"), flush=True)
    s2 = RawSession(HOST, PORT, timeout=60)
    start = time.perf_counter()
    expired_at = None
    while time.perf_counter() - start < 280:
        time.sleep(5)
        a = activity(s2)
        elapsed = time.perf_counter() - start
        out["poll"].append({"t_s": round(elapsed, 1), **a})
        print(round(elapsed, 1), a, flush=True)
        if "active" in a and a["active"] == 0:
            expired_at = elapsed
            break
    out["expired_after_since_fetch_s"] = round(time.perf_counter() - last_fetch, 1) if expired_at else None
    out["expired_after_disconnect_s"] = round(expired_at, 1) if expired_at else None
    st3, body3 = s2.request("GET", f"/api/database/{CONN}/query/{qid}?max=500", retry=False)
    out["get_after_expiry_status"] = st3
    out["get_after_expiry_body_head"] = body3[:300].decode("utf-8", "replace")
    out["activity_after_get"] = activity(s2)
    s2.close()
    (OUT / "summary_18001_stream_ttl.json").write_text(json.dumps(out, ensure_ascii=False, indent=2), encoding="utf-8")
    print("DONE", out["expired_after_since_fetch_s"], st3, out["get_after_expiry_body_head"][:120], flush=True)


if __name__ == "__main__":
    main()
