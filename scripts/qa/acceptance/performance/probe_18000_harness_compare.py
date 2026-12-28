"""Is the 18000-vs-18001 gap caused by the client harness (requests) or by the server?

Runs the same 3 cheap endpoints on 18000 with RawSession (whole request in one
sendall, TCP_NODELAY, keep-alive) and compares to the requests-based baseline.
"""
import json

from perf_lib import OUT, run_cell, write_summary
from raw_http import RawSession

HOST, PORT = "127.0.0.1", 18000
PG = "bc4515bed4bf6c3993a1b987ba39f403"
SUITE = "18000_rawclient"


def raw_call(method, path, body=None):
    def call(s):
        status, data = s.request(method, path, json_body=body)
        rec = {"status": status, "bytes": len(data), "ok": status == 200}
        if status == 200 and body is not None:
            try:
                j = json.loads(data)
                rec["rowcount"] = j.get("rowCount")
                rec["server_elapsed_ms"] = j.get("elapsedMs")
            except Exception:  # noqa: BLE001
                rec["ok"] = False
        return rec
    return call


rows = []
sf = lambda: RawSession(HOST, PORT)
cells = [
    ("healthz_raw", "GET", "/healthz", None),
    ("connections_list_raw", "GET", "/api/connections", None),
    ("pg_query_select1_raw", "POST", f"/api/database/{PG}/query", {"sql": "SELECT 1 AS one", "limit": 10}),
]
for name, m, p, body in cells:
    for c in (1, 10, 30):
        s, row = run_cell(SUITE, name, raw_call(m, p, body), c, max_requests=500, max_duration=8.0, session_factory=sf)
        rows.append(row)
write_summary(SUITE, rows)
print("done")
