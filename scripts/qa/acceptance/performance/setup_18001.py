"""Create the isolated performance fixture on the WSL 18001 standalone instance.

Creates:
  * connection qa-perf-pg-admin (to PG database postgres)
  * database omni_perf_qa_<stamp> on the WSL PostgreSQL server
  * connection qa-perf-pg to that database
  * table perf_rows with 100k generated rows (~20 MB JSON result payload)

State (ids / db names) is saved to the performance output directory so the
cleanup script can find it.  The password is not written to output.
"""
import json
import sys
import time
from pathlib import Path

import requests

BASE = "http://localhost:18001"
HERE = Path(__file__).resolve().parent
OUT = HERE.parents[3] / "docs" / "qa" / "acceptance-2026-12-24" / "performance"
OUT.mkdir(parents=True, exist_ok=True)
STATE = OUT / "fixture_18001.json"

s = requests.Session()


def jprint(label, *args):
    print(label, *args, flush=True)


def api(method, path, **kw):
    r = s.request(method, BASE + path, timeout=kw.pop("timeout", 120), **kw)
    return r


def exec_sql(conn_id, sql, timeout=120):
    """Run a write SQL through the safety gateway (challenge -> confirm -> retry)."""
    body = {"sql": sql}
    r = s.post(BASE + f"/api/database/{conn_id}/exec", json=body, timeout=timeout)
    if r.status_code == 200:
        return r
    if r.status_code == 428:
        ch = r.json()
        cid = ch.get("challengeId")
        cr = s.post(BASE + f"/api/database/{conn_id}/safety/confirm", json={"challengeId": cid}, timeout=30)
        if cr.status_code != 200:
            raise RuntimeError(f"confirm failed {cr.status_code}: {cr.text[:500]}")
        token = cr.json()["token"]
        r = s.post(BASE + f"/api/database/{conn_id}/exec", json=body, headers={"X-Omni-Confirm": token}, timeout=timeout)
    return r


def main():
    st = {"base": BASE, "created_at": int(time.time())}
    conns = api("GET", "/api/connections").json()
    jprint("existing connections:", [(c.get("id"), c.get("name")) for c in conns])
    if conns:
        raise SystemExit("18001 is not empty; refusing to overwrite state")

    # 1. admin connection to the postgres maintenance database
    admin = {
        "name": "qa-perf-pg-admin",
        "category": "database",
        "type": "postgresql",
        "host": "127.0.0.1",
        "port": 5432,
        "user": "postgres",
        "password": "postgres",
        "database": "postgres",
        "groupId": "default",
    }
    r = api("POST", "/api/connections", json=admin)
    jprint("create admin:", r.status_code, r.text[:300])
    r.raise_for_status()
    admin_id = r.json()["id"]
    st["admin_conn_id"] = admin_id

    r = api("POST", f"/api/database/{admin_id}/query", json={"sql": "SELECT version() AS v, current_database() AS db", "limit": 5})
    jprint("admin query:", r.status_code, r.text[:600])
    ver = r.json()["rows"][0][0]

    stamp = time.strftime("%Y%m%d_%H%M%S")
    dbname = "omni_perf_qa_" + stamp
    st["db"] = dbname
    r = exec_sql(admin_id, f'CREATE DATABASE "{dbname}"')
    jprint("create db:", r.status_code, r.text[:300])
    if r.status_code != 200:
        raise SystemExit("create database failed")

    # 2. connection targeting the new database
    main_cfg = dict(admin)
    main_cfg.update({"name": "qa-perf-pg", "database": dbname})
    r = api("POST", "/api/connections", json=main_cfg)
    jprint("create main conn:", r.status_code, r.text[:200])
    r.raise_for_status()
    main_id = r.json()["id"]
    st["conn_id"] = main_id

    # 3. schema + data
    ddl = [
        "CREATE TABLE perf_rows (id integer PRIMARY KEY, label text NOT NULL, payload text NOT NULL, created_at timestamptz NOT NULL, amount numeric(12,2) NOT NULL)",
        "INSERT INTO perf_rows (id, label, payload, created_at, amount) "
        "SELECT g, 'item-' || g, repeat(md5(g::text), 4), timestamptz '2026-01-01 00:00:00+00' + (g || ' seconds')::interval, (g % 1000)::numeric + 0.50 "
        "FROM generate_series(1, 100000) AS g",
        "CREATE INDEX perf_rows_created_idx ON perf_rows (created_at)",
        "ANALYZE perf_rows",
    ]
    for sql in ddl:
        t0 = time.perf_counter()
        r = exec_sql(main_id, sql, timeout=300)
        jprint(f"ddl [{sql[:44]}...] -> {r.status_code} {time.perf_counter()-t0:.2f}s {r.text[:200]}")
        if r.status_code != 200:
            raise SystemExit("fixture ddl failed")

    r = api("POST", f"/api/database/{main_id}/query",
            json={"sql": "SELECT count(*) AS n, pg_size_pretty(pg_total_relation_size('perf_rows')) AS sz FROM perf_rows"})
    jprint("count:", r.text[:300])

    st["pg_version"] = ver
    st["created_at_iso"] = time.strftime("%Y-%m-%dT%H:%M:%S%z")
    STATE.write_text(json.dumps(st, ensure_ascii=False, indent=2), encoding="utf-8")
    jprint("state ->", STATE)


if __name__ == "__main__":
    main()
