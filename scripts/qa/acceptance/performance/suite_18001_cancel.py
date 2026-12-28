"""18001: server-side timeout / cancellation / disconnect behavior.

A  non-stream query aborted by closing the client socket -> how fast does the
   PostgreSQL backend stop the query (pg_stat_activity)?
B  stream session survives abrupt client disconnect (WithoutCancel, stateful
   across HTTP requests); explicit DELETE releases it.
C  client sends headers + partial body and stalls -> is there a ReadTimeout?
D  long query (pg_sleep(2)) runs to completion: no statement timeout.
Also SHOW statement_timeout / idle_in_transaction_session_timeout.
"""
from __future__ import annotations

import json
import socket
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
NOW = lambda: datetime.now().astimezone().isoformat(timespec="milliseconds")

results = {}


def q(session, conn_id, sql, limit=50):
    st, body = session.request("POST", f"/api/database/{conn_id}/query", {"sql": sql, "limit": limit})
    return st, json.loads(body)


def activity(session):
    sql = ("SELECT pid, state, wait_event_type, wait_event, left(query, 90) AS q, "
           "extract(epoch from (now()-query_start))::float8 AS dur_s "
           f"FROM pg_stat_activity WHERE datname = '{DB}' ORDER BY pid")
    st, j = q(session, ADMIN, sql, 100)
    assert st == 200, (st, j)
    cols = [c["name"] for c in j["columns"]]
    return [dict(zip(cols, r)) for r in j["rows"]]


def raw_socket():
    s = socket.create_connection((HOST, PORT), timeout=20)
    s.settimeout(20)
    s.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
    return s


def post_bytes(path, payload, extra_headers=b""):
    body = json.dumps(payload, separators=(",", ":")).encode("utf-8")
    head = (f"POST {path} HTTP/1.1\r\nHost: {HOST}:{PORT}\r\n"
            f"Content-Type: application/json\r\nContent-Length: {len(body)}\r\n"
            f"Connection: close\r\n").encode() + extra_headers + b"\r\n"
    return head + body


def main():
    s = RawSession(HOST, PORT, timeout=60)
    st, j = q(s, ADMIN, "SHOW statement_timeout", 5)
    st2, j2 = q(s, ADMIN, "SHOW idle_in_transaction_session_timeout", 5)
    results["pg_limits"] = {"statement_timeout": j["rows"], "idle_in_transaction_session_timeout": j2["rows"],
                            "status": [st, st2]}
    print("limits", results["pg_limits"], flush=True)
    st, j = q(s, ADMIN, "SHOW max_connections", 5)
    results["max_connections"] = j["rows"]
    base = activity(s)
    results["activity_baseline"] = base
    print("baseline activity:", [(r["pid"], r["state"], r["q"][:40]) for r in base], flush=True)

    # ---------- A: close socket while pg_sleep(10) runs ----------
    a_runs = []
    for rep in range(2):
        sock = raw_socket()
        data = post_bytes(f"/api/database/{CONN}/query", {"sql": "SELECT pg_sleep(10) AS slow, 42 AS answer", "limit": 10})
        t_send = time.perf_counter()
        sock.sendall(data)
        time.sleep(0.5)
        seen_pre = [r for r in activity(s) if "pg_sleep(10)" in (r["q"] or "")]
        t_close = time.perf_counter()
        sock.close()
        t0 = time.perf_counter()
        timeline = []
        gone_at = None
        while time.perf_counter() - t0 < 15:
            act = activity(s)
            act_sleep = [r for r in act if "pg_sleep(10)" in (r["q"] or "") and r["state"] == "active"]
            timeline.append({"t_since_close_s": round(time.perf_counter() - t0, 3),
                             "n_active_sleep": len(act_sleep),
                             "states": sorted((r["state"], r["wait_event"]) for r in act)})
            if seen_pre and not act_sleep:
                gone_at = round(time.perf_counter() - t0, 3)
                break
            time.sleep(0.05)
        # pool state after
        time.sleep(0.2)
        after = activity(s)
        qp = time.perf_counter()
        stq, jq = q(s, CONN, "SELECT 42 AS ok", 5)
        qms = (time.perf_counter() - qp) * 1000
        a_runs.append({"rep": rep, "pre_active_sleep_rows": len(seen_pre), "pre_rows": seen_pre,
                       "pre_elapsed_s": round(time.perf_counter() - t_send, 3),
                       "active_quit_after_close_s": gone_at,
                       "timeline_first": timeline[:6], "timeline_len": len(timeline),
                       "activity_after": after, "post_query_status": stq, "post_query_ok": jq.get("rows"),
                       "post_query_ms": round(qms, 2)})
        print("A rep", rep, "pre", len(seen_pre), "gone_at", gone_at, "after states",
              [(r["state"], r["q"][:30]) for r in after], flush=True)
        time.sleep(0.3)
    results["A_close_socket_sleep_query"] = a_runs

    # ---------- B: stream session survives client disconnect ----------
    s2 = RawSession(HOST, PORT, timeout=60)
    st, body = s2.request("POST", f"/api/database/{CONN}/query/stream", {"sql": BIGSQL, "chunk": 500})
    jb = json.loads(body)
    first_qid = jb.get("queryId")
    print("B stream start", st, "qid", first_qid, "rows", len(jb.get("rows", [])), flush=True)
    s2.close()  # abrupt disconnect, without DELETE
    time.sleep(0.8)
    act1 = activity(s)
    s3 = RawSession(HOST, PORT, timeout=60)
    stg, bodyg = s3.request("GET", f"/api/database/{CONN}/query/{first_qid}?max=500")
    jg = json.loads(bodyg)
    act_after_fetch = activity(s)
    std, bodyd = s3.request("DELETE", f"/api/database/{CONN}/query/{first_qid}")
    time.sleep(0.5)
    act2 = activity(s)
    results["B_stream_survives_disconnect"] = {
        "start_status": st, "first_chunk_rows": len(jb.get("rows", [])), "queryId": first_qid,
        "activity_while_open_after_disconnect": act1,
        "get_after_disconnect_status": stg, "get_after_disconnect_rows": len(jg.get("rows", [])),
        "get_after_disconnect_fetched": jg.get("fetched"), "get_after_disconnect_done": jg.get("done"),
        "activity_after_get": act_after_fetch,
        "delete_status": std, "delete_bytes": len(bodyd),
        "activity_after_delete": act2}
    print("B after disconnect: GET", stg, len(jg.get("rows", [])), "DELETE", std,
          "states", [(r["state"], r["q"][:25]) for r in act1], "->", [(r["state"], r["q"][:25]) for r in act2], flush=True)

    # ---------- C: partial body, client stalls ----------
    sock = raw_socket()
    body = b'{"sql":"SELECT '
    head = (f"POST /api/database/{CONN}/query HTTP/1.1\r\nHost: {HOST}:{PORT}\r\n"
            f"Content-Type: application/json\r\nContent-Length: 100\r\nConnection: close\r\n\r\n").encode()
    sock.sendall(head + body)
    t0 = time.perf_counter()
    sock.settimeout(0.5)
    got_early = None
    try:
        d = sock.recv(100)
        got_early = len(d)
    except socket.timeout:
        pass
    time.sleep(2.5)
    try:
        sock.settimeout(0.2)
        d2 = sock.recv(100)
        state = "closed" if d2 == b"" else f"data:{len(d2)}"
    except socket.timeout:
        state = "still_waiting"
    stalled_for = round(time.perf_counter() - t0, 2)
    # is the server still healthy while this stalled request sits there?
    hp = time.perf_counter()
    st_h = None
    try:
        import urllib.request
        with urllib.request.urlopen(f"http://{HOST}:{PORT}/healthz", timeout=5) as r:
            st_h = r.status
    except Exception as e:  # noqa: BLE001
        st_h = str(e)
    hms = (time.perf_counter() - hp) * 1000
    sock.close()
    results["C_partial_body_stall"] = {"stalled_s": stalled_for, "early_response_bytes": got_early,
                                       "socket_state_after_stall": state, "healthz_status": st_h,
                                       "healthz_ms": round(hms, 2)}
    print("C:", results["C_partial_body_stall"], flush=True)

    # ---------- D: pg_sleep(2) runs to completion; no server timeout ----------
    t0 = time.perf_counter()
    std, jd = q(s, CONN, "SELECT pg_sleep(2) AS slow, 7 AS answer", 10)
    tms = (time.perf_counter() - t0) * 1000
    results["D_sleep_runs_to_completion"] = {"status": std, "ms": round(tms, 1), "rows": jd.get("rows"),
                                             "elapsedMs": jd.get("elapsedMs")}
    print("D sleep:", round(tms, 1), "ms", std, flush=True)

    # ---------- E: repeated aborts do not leak pool connections ----------
    for i in range(5):
        sock = raw_socket()
        sock.sendall(post_bytes(f"/api/database/{CONN}/query", {"sql": "SELECT pg_sleep(5)"}))
        time.sleep(0.2)
        sock.close()
    time.sleep(1.5)
    act = activity(s)
    qst, qj = q(s, CONN, "SELECT 1 AS ok", 5)
    results["E_aborts5"] = {"activity": act, "quick_query_status": qst, "quick_query_rows": qj.get("rows")}
    print("E after 5 aborts:", [(r["state"], r["q"][:40]) for r in act], "quick", qst, flush=True)

    s.close(); s3.close()
    (OUT / "summary_18001_cancel.json").write_text(
        json.dumps({"generated_at": NOW(), "fixture": FIX, "results": results}, ensure_ascii=False, indent=2), encoding="utf-8")
    print("wrote summary_18001_cancel.json", flush=True)


if __name__ == "__main__":
    main()
