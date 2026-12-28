"""18000 baseline with the RawSession harness (comparable to the 18001 matrix).

The earlier requests-based 18000 numbers (summary_18000_baseline.*) are a
client artifact: at c=30 requests gets 727 rps on /healthz while a raw
single-sendall keep-alive socket gets ~6146 rps on the same server.
"""
import json
import time

from perf_lib import OUT, run_cell, write_summary
from raw_http import RawSession, timed

HOST, PORT = "127.0.0.1", 18000
PG = "bc4515bed4bf6c3993a1b987ba39f403"
MY = "25b1a3371df6b96c40b29afffdd89c4b"
RD = "2b038258fdfc956be0068eed4b00906a"
SUITE = "18000_baseline_raw"
sf = lambda: RawSession(HOST, PORT)


def raw_call(method, path, body=None, check=None):
    def call(s):
        status, data = s.request(method, path, json_body=body)
        rec = {"status": status, "bytes": len(data), "ok": status == 200}
        if status == 200 and check is not None:
            try:
                j = json.loads(data)
            except Exception:  # noqa: BLE001
                rec["ok"] = False
                rec["err"] = "bad_json"
                return rec
            if not check(j):
                rec["ok"] = False
                rec["err"] = "check_failed"
            if isinstance(j, dict):
                rec["rowcount"] = j.get("rowCount")
                rec["server_elapsed_ms"] = j.get("elapsedMs")
        elif status != 200:
            rec["err"] = data[:160].decode("utf-8", "replace")
        return rec
    return call


def main():
    cells = [
        ("healthz", raw_call("GET", "/healthz"), [1, 10, 30], 500, 8.0),
        ("connections_list", raw_call("GET", "/api/connections", check=lambda j: isinstance(j, list)), [1, 10, 30], 500, 8.0),
        ("conn_health_cached", raw_call("GET", "/api/connections/health", check=lambda j: isinstance(j, list)), [1, 10, 30], 500, 6.0),
        ("conn_health_force", raw_call("GET", "/api/connections/health?force=1", check=lambda j: isinstance(j, list)), [1, 3], 4, 20.0),
        ("pg_query_select1", raw_call("POST", f"/api/database/{PG}/query",
                                      {"sql": "SELECT 1 AS one", "limit": 10}, check=lambda j: j.get("rowCount") == 1), [1, 10, 30], 500, 8.0),
        ("pg_databases", raw_call("GET", f"/api/database/{PG}/databases", check=lambda j: isinstance(j, list)), [1, 10], 300, 8.0),
        ("pg_tables", raw_call("GET", f"/api/database/{PG}/tables?database=postgres", check=lambda j: isinstance(j, list)), [1, 10], 300, 8.0),
        ("pg_stats", raw_call("GET", f"/api/database/{PG}/stats", check=lambda j: isinstance(j, (dict, list))), [1, 3], 20, 15.0),
        ("mysql_query_select1", raw_call("POST", f"/api/database/{MY}/query",
                                         {"sql": "SELECT 1 AS one", "limit": 10}, check=lambda j: j.get("rowCount") == 1), [1, 10], 300, 8.0),
        ("redis_info", raw_call("GET", f"/api/redis/{RD}/info", check=lambda j: isinstance(j, (dict, list))), [1, 10], 200, 8.0),
        ("auth_audits", raw_call("GET", "/api/auth/audits", check=lambda j: isinstance(j, (dict, list))), [1, 10], 200, 6.0),
    ]
    rows = []
    for name, fn, concs, cap, dur in cells:
        for c in concs:
            if name == "conn_health_cached":
                w = RawSession(HOST, PORT)
                w.request("GET", "/api/connections/health?force=1")
                w.close()
            this_cap = cap
            if name == "conn_health_force":
                this_cap = 4 if c == 1 else 3
            elif name == "pg_stats":
                this_cap = 20 if c == 1 else 12
            s, row = run_cell(SUITE, name, fn, c, max_requests=this_cap, max_duration=dur, session_factory=sf)
            rows.append(row)
            if name in ("conn_health_force", "pg_stats"):
                time.sleep(1.0)
    write_summary(SUITE, rows)

    print("== 18000 big result generate_series 10000 with RawSession (c=1, 3 reps) ==")
    big = []
    s = RawSession(HOST, PORT)
    for rep in range(3):
        st, b, ms = timed(s, "POST", f"/api/database/{PG}/query",
                          {"sql": "SELECT g AS n, md5(g::text) AS h FROM generate_series(1,10000) g", "limit": 0})
        j = json.loads(b) if st == 200 else {}
        big.append({"rep": rep, "status": st, "ms": round(ms, 2), "bytes": len(b),
                    "rowCount": j.get("rowCount"), "server_elapsed_ms": j.get("elapsedMs")})
        print(big[-1])
    s.close()
    (OUT / "summary_18000_bigresult_raw.json").write_text(json.dumps(big, ensure_ascii=False, indent=2), encoding="utf-8")


if __name__ == "__main__":
    main()
