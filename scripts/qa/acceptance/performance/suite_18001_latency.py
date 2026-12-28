"""18001 (WSL standalone + SQLite, isolated) latency matrix at c=1/10/30.

Harness: RawSession (whole HTTP request in one sendall) to avoid the ~40ms
WSL-localhost delayed-ACK artifact that Python requests shows on keep-alive POST.
Endpoints: /healthz, connections list (SQLite metadata), connection health cached,
connection health force probe (2 conns), PG SELECT one row, PG databases listing,
PG stats, SELECT 1.  Every sample -> raw/18001_latency_samples.jsonl.
"""
import json

from perf_lib import OUT, run_cell, write_summary
from raw_http import RawSession

HOST = "localhost"
PORT = 18001
ST = json.loads((OUT / "fixture_18001.json").read_text(encoding="utf-8"))
CONN = ST["conn_id"]

SUITE = "18001_latency"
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
            rec["rowcount"] = len(j["rows"]) if isinstance(j, dict) and "rows" in j else None
            rec["server_elapsed_ms"] = j.get("elapsedMs") if isinstance(j, dict) else None
            if not check(j):
                rec["ok"] = False
                rec["err"] = "check_failed"
        elif status != 200:
            rec["err"] = data[:160].decode("utf-8", "replace")
        return rec
    return call


def main():
    cells = [
        ("healthz", raw_call("GET", "/healthz", check=None)),
        ("connections_list", raw_call("GET", "/api/connections", check=lambda j: isinstance(j, list))),
        ("conn_health_cached", raw_call("GET", "/api/connections/health", check=lambda j: isinstance(j, list))),
        ("conn_health_force", raw_call("GET", "/api/connections/health?force=1", check=lambda j: isinstance(j, list))),
        ("db_databases", raw_call("GET", f"/api/database/{CONN}/databases", check=lambda j: isinstance(j, list))),
        ("pg_stats", raw_call("GET", f"/api/database/{CONN}/stats", check=lambda j: isinstance(j, dict))),
        ("query_pg_small", raw_call("POST", f"/api/database/{CONN}/query",
                                    body={"sql": "SELECT id, label, amount FROM perf_rows WHERE id = 42", "limit": 10},
                                    check=lambda j: j.get("rowCount") == 1)),
        ("query_select1", raw_call("POST", f"/api/database/{CONN}/query",
                                   body={"sql": "SELECT 1 AS one", "limit": 10},
                                   check=lambda j: j.get("rowCount") == 1)),
    ]

    rows = []
    for name, fn in cells:
        for c in (1, 10, 30):
            cap = 2000 if name not in ("pg_stats", "conn_health_force", "db_databases") else 600
            if name == "conn_health_cached":
                # populate the 45s health cache immediately before the measured cell
                warm = RawSession(HOST, PORT)
                warm.request("GET", "/api/connections/health?force=1")
                warm.close()
            s, row = run_cell(SUITE, name, fn, c, max_requests=cap, max_duration=12.0,
                              warmup=2, session_factory=sf)
            rows.append(row)
    write_summary(SUITE, rows)


if __name__ == "__main__":
    main()
