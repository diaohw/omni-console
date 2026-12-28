"""Cleanup of the isolated 18001 performance fixture.

1. delete qa-perf-pg connection (closes its cached PG pool if the app does so)
2. terminate any leftover backends on the fixture database (admin conn)
3. DROP DATABASE via the safety gateway (challenge -> confirm -> retry)
4. delete qa-perf-pg-admin connection
5. verify: 18001 connections empty, pg_database has no omni_perf_qa_* database
Writes cleanup_18001_result.json.
"""
from __future__ import annotations

import json
import time
from datetime import datetime
from pathlib import Path

import requests

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
OUT = ROOT / "docs/qa/acceptance-2026-12-24/performance"
FIX = json.loads((OUT / "fixture_18001.json").read_text(encoding="utf-8"))
BASE = "http://localhost:18001"
DB = FIX["db"]
s = requests.Session()
res = {"started_at": datetime.now().astimezone().isoformat(timespec="seconds")}


def api(method, path, **kw):
    return s.request(method, BASE + path, timeout=kw.pop("timeout", 120), **kw)


def exec_sql(conn_id, sql, timeout=120):
    body = {"sql": sql}
    r = s.post(BASE + f"/api/database/{conn_id}/exec", json=body, timeout=timeout)
    if r.status_code == 200:
        return r
    if r.status_code == 428:
        cid = r.json().get("challengeId")
        cr = s.post(BASE + f"/api/database/{conn_id}/safety/confirm", json={"challengeId": cid}, timeout=30)
        if cr.status_code != 200:
            raise RuntimeError(f"confirm failed {cr.status_code}: {cr.text[:300]}")
        token = cr.json()["token"]
        r = s.post(BASE + f"/api/database/{conn_id}/exec", json=body, headers={"X-Omni-Confirm": token}, timeout=timeout)
    return r


def main():
    conns = api("GET", "/api/connections").json()
    res["connections_before"] = [(c["id"], c["name"]) for c in conns]
    print("before:", res["connections_before"], flush=True)

    # 1. delete fixture connection
    r = api("DELETE", f"/api/connections/{FIX['conn_id']}")
    res["delete_main_conn_status"] = r.status_code
    print("delete main conn", r.status_code, r.text[:120], flush=True)

    # 2. terminate leftover backends on fixture db (if any)
    r = api("POST", f"/api/database/{FIX['admin_conn_id']}/query",
            json={"sql": f"SELECT count(*) AS n FROM pg_stat_activity WHERE datname = '{DB}'", "limit": 5})
    res["activity_before_drop"] = r.json() if r.status_code == 200 else r.text[:300]

    r = api("POST", f"/api/database/{FIX['admin_conn_id']}/query",
            json={"sql": f"SELECT pg_terminate_backend(pid) AS killed FROM pg_stat_activity WHERE datname = '{DB}'", "limit": 20})
    res["terminate_status"] = r.status_code
    res["terminate_body"] = r.text[:300]
    print("terminate:", r.status_code, r.text[:200], flush=True)
    time.sleep(0.5)

    # 3. drop database via safety gateway
    r = exec_sql(FIX["admin_conn_id"], f'DROP DATABASE IF EXISTS "{DB}"')
    res["drop_status"] = r.status_code
    res["drop_body"] = r.text[:300]
    print("drop db:", r.status_code, r.text[:200], flush=True)

    # 4. verify DB absent via admin conn, then delete admin connection
    r = api("POST", f"/api/database/{FIX['admin_conn_id']}/query",
            json={"sql": "SELECT datname FROM pg_database WHERE datname LIKE 'omni_perf_qa_%' ORDER BY datname", "limit": 20})
    res["remaining_qa_dbs"] = r.json() if r.status_code == 200 else r.text[:300]
    print("remaining qa dbs:", str(res["remaining_qa_dbs"])[:300], flush=True)

    r = api("DELETE", f"/api/connections/{FIX['admin_conn_id']}")
    res["delete_admin_conn_status"] = r.status_code
    print("delete admin conn", r.status_code, r.text[:120], flush=True)

    time.sleep(0.5)
    conns = api("GET", "/api/connections").json()
    res["connections_after"] = [(c["id"], c["name"]) for c in conns]
    res["healthz"] = api("GET", "/healthz").status_code
    res["finished_at"] = datetime.now().astimezone().isoformat(timespec="seconds")
    (OUT / "cleanup_18001_result.json").write_text(json.dumps(res, ensure_ascii=False, indent=2), encoding="utf-8")
    print("after:", res["connections_after"], "healthz", res["healthz"], flush=True)


if __name__ == "__main__":
    main()
