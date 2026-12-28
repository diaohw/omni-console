"""18000 (original standalone + PostgreSQL metadata + 15 configured connections) baseline.

Careful: 18000 is shared with the functional/security/frontend groups and is the
real deployment.  Load is intentionally light (c<=30 on cheap read endpoints,
c=1..3 on expensive probes, max_duration 6-8s).  Every sample is written to
raw/18000_baseline_samples.jsonl with a timestamp so concurrent-team noise can
be assessed.  The 18001 isolated run at the same time is the control.

Endpoints are read-only. A big-result test uses generate_series (no DDL).
"""
import json

from perf_lib import OUT, run_cell, write_summary
import requests

BASE = "http://127.0.0.1:18000"
PG = "bc4515bed4bf6c3993a1b987ba39f403"
MY = "25b1a3371df6b96c40b29afffdd89c4b"
RD = "2b038258fdfc956be0068eed4b00906a"
SUITE = "18000_baseline"


def json_call(method, path, body=None, check=None):
    def call(s):
        r = s.request(method, BASE + path, json=body, timeout=30)
        rec = {"status": r.status_code, "bytes": len(r.content), "ok": r.status_code == 200}
        if r.status_code == 200 and check is not None:
            try:
                j = r.json()
            except Exception:  # noqa: BLE001
                rec["ok"] = False
                rec["err"] = "bad_json"
                return rec
            if not check(j):
                rec["ok"] = False
                rec["err"] = "check_failed:" + r.text[:120]
            if isinstance(j, dict):
                rec["rowcount"] = j.get("rowCount")
                rec["server_elapsed_ms"] = j.get("elapsedMs")
        elif r.status_code != 200:
            rec["err"] = r.text[:160]
        return rec
    return call


def main():
    cells = [
        ("healthz", json_call("GET", "/healthz"), [1, 10, 30], 500, 8.0),
        ("connections_list", json_call("GET", "/api/connections", check=lambda j: isinstance(j, list)), [1, 10, 30], 500, 8.0),
        ("conn_health_cached", json_call("GET", "/api/connections/health", check=lambda j: isinstance(j, list)), [1, 10, 30], 500, 6.0),
        ("conn_health_force", json_call("GET", "/api/connections/health?force=1", check=lambda j: isinstance(j, list)), [1, 3], 6, 20.0),
        ("pg_query_select1", json_call("POST", f"/api/database/{PG}/query",
                                       {"sql": "SELECT 1 AS one", "limit": 10}, check=lambda j: j.get("rowCount") == 1), [1, 10, 30], 500, 8.0),
        ("pg_databases", json_call("GET", f"/api/database/{PG}/databases", check=lambda j: isinstance(j, list)), [1, 10], 300, 8.0),
        ("pg_tables", json_call("GET", f"/api/database/{PG}/tables?database=postgres", check=lambda j: isinstance(j, list)), [1, 10], 300, 8.0),
        ("pg_stats", json_call("GET", f"/api/database/{PG}/stats", check=lambda j: isinstance(j, (dict, list))), [1, 3], 30, 15.0),
        ("mysql_query_select1", json_call("POST", f"/api/database/{MY}/query",
                                          {"sql": "SELECT 1 AS one", "limit": 10}, check=lambda j: j.get("rowCount") == 1), [1, 10], 300, 8.0),
        ("redis_info", json_call("GET", f"/api/redis/{RD}/info", check=lambda j: isinstance(j, (dict, list))), [1, 10], 200, 8.0),
        ("auth_audits", json_call("GET", "/api/auth/audits", check=lambda j: isinstance(j, (dict, list))), [1, 10], 200, 6.0),
    ]

    rows = []
    for name, fn, concs, cap, dur in cells:
        for c in concs:
            # health cache TTL=45s: force-refresh right before a cached cell so the
            # whole cell measures the cache-hit path, not background 15-conn probes.
            if name == "conn_health_cached":
                s0 = requests.Session()
                try:
                    s0.get(BASE + "/api/connections/health?force=1", timeout=60)
                finally:
                    s0.close()
            this_cap = cap
            if name == "conn_health_force":
                this_cap = 4 if c == 1 else 3
            elif name == "pg_stats":
                this_cap = 20 if c == 1 else 12
            s, row = run_cell(SUITE, name, fn, c, max_requests=this_cap, max_duration=dur)
            rows.append(row)
            # small pause so a slow cell does not bleed into the next endpoint
            if name in ("conn_health_force", "pg_stats"):
                import time
                time.sleep(1.0)

    write_summary(SUITE, rows)

    # big result on 18000 (read-only generate_series; no DDL, no temp table left behind)
    print("== 18000 big result generate_series 10000 (c=1, 3 reps) ==")
    big = []
    s = requests.Session()
    for rep in range(3):
        payload = {"sql": "SELECT g AS n, md5(g::text) AS h FROM generate_series(1,10000) g", "limit": 0}
        import time
        t0 = time.perf_counter()
        r = s.post(BASE + f"/api/database/{PG}/query", json=payload, timeout=60)
        ms = (time.perf_counter() - t0) * 1000
        ok = r.status_code == 200
        j = r.json() if ok else {}
        big.append({"rep": rep, "status": r.status_code, "ms": round(ms, 2), "bytes": len(r.content),
                    "rowCount": j.get("rowCount"), "server_elapsed_ms": j.get("elapsedMs")})
        print(big[-1])
    s.close()
    (OUT / "summary_18000_bigresult.json").write_text(json.dumps(big, ensure_ascii=False, indent=2), encoding="utf-8")


if __name__ == "__main__":
    main()
