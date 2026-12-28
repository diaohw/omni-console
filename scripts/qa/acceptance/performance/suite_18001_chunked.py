"""18001: honest chunked streaming (chunk=500 + fetch max=500), default/clamp, abort, pool isolation.

Writes:
  docs/qa/acceptance-2026-12-24/performance/raw/18001_chunked_runs.jsonl
  docs/qa/acceptance-2026-12-24/performance/summary_18001_chunked.json/.csv
"""
from __future__ import annotations

import json
import math
import statistics
import time
from datetime import datetime
from pathlib import Path

from raw_http import RawSession, timed

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
OUT = ROOT / "docs/qa/acceptance-2026-12-24/performance"
RAW = OUT / "raw"
RAW.mkdir(parents=True, exist_ok=True)
FIX = json.loads((OUT / "fixture_18001.json").read_text(encoding="utf-8"))
HOST, PORT = "localhost", 18001
CONN = FIX["conn_id"]
ADMIN = FIX["admin_conn_id"]
SQL = "SELECT id, label, payload, created_at, amount FROM perf_rows ORDER BY id"

runs_path = RAW / "18001_chunked_runs.jsonl"
runs_path.write_text("", encoding="utf-8")


def log(rec):
    rec["ts"] = datetime.now().astimezone().isoformat(timespec="milliseconds")
    with runs_path.open("a", encoding="utf-8") as f:
        f.write(json.dumps(rec, ensure_ascii=False) + "\n")


def pct(xs, p):
    if not xs:
        return None
    xs = sorted(xs)
    k = min(len(xs) - 1, max(0, math.ceil(p / 100.0 * len(xs)) - 1))
    return round(xs[k], 3)


def stats(xs):
    return {"n": len(xs), "p50": pct(xs, 50), "p95": pct(xs, 95), "p99": pct(xs, 99),
            "max": round(max(xs), 3) if xs else None, "mean": round(statistics.fmean(xs), 3) if xs else None}


def stream_start(sess, sql=SQL, chunk=500, limit=0):
    st, body, ms = timed(sess, "POST", f"/api/database/{CONN}/query/stream",
                         {"sql": sql, "limit": limit, "chunk": chunk})
    return st, json.loads(body), ms


def stream_fetch(sess, qid, max_rows=None):
    q = f"/api/database/{CONN}/query/{qid}" + (f"?max={max_rows}" if max_rows is not None else "")
    st, body, ms = timed(sess, "GET", q)
    return st, json.loads(body), ms


def stream_close(sess, qid):
    st, body, ms = timed(sess, "DELETE", f"/api/database/{CONN}/query/{qid}")
    return st, ms


def query(conn, sql, timeout=60.0):
    s = RawSession(HOST, PORT, timeout=timeout)
    try:
        st, body, ms = timed(s, "POST", f"/api/database/{conn}/query", {"sql": sql})
        return st, json.loads(body), ms
    finally:
        s.close()


print("== A. true 500-row chunks (chunk=500, fetch max=500) x3 ==")
chunked_summary = []
for rep in range(3):
    sess = RawSession(HOST, PORT)
    st, d, start_ms = stream_start(sess, chunk=500)
    assert st == 200, (st, d)
    qid = d["queryId"]
    times = [start_ms]
    sizes = [d["rowCount"]]
    rows = d["rowCount"]
    fetched_last = d["fetched"]
    done = d["done"]
    while not done and len(times) < 1000:
        st, d, ms = stream_fetch(sess, qid, 500)
        assert st == 200, (st, d)
        times.append(ms)
        sizes.append(d["rowCount"])
        rows += d["rowCount"]
        fetched_last = d["fetched"]
        done = d["done"]
    sess.close()
    rec = {"section": "A_chunk500_max500", "rep": rep, "chunks": len(times), "rows": rows,
           "done": done, "fetched": fetched_last, "first_chunk_ms": round(start_ms, 3),
           "total_ms": round(sum(times), 3),
           "chunk_ms": stats(times[1:]), "all_ms": stats(times),
           "sizes_head": sizes[:3], "sizes_tail": sizes[-3:],
           "nonzero_sizes_min": min([x for x in sizes if x > 0] + [0]),
           "nonzero_sizes_max": max(sizes), "zero_chunks": sizes.count(0)}
    log(rec)
    chunked_summary.append(rec)
    print(json.dumps({k: rec[k] for k in ("rep", "chunks", "rows", "done", "first_chunk_ms", "total_ms", "chunk_ms", "zero_chunks", "sizes_tail")}, ensure_ascii=False))

print("== B. default fetch size after chunk=500 (GET without max) ==")
sess = RawSession(HOST, PORT)
st, d, _ = stream_start(sess, chunk=500)
qid = d["queryId"]
st, d, ms = stream_fetch(sess, qid, None)
rec = {"section": "B_default_fetch", "status": st, "rowCount": d.get("rowCount"), "fetched": d.get("fetched"),
       "done": d.get("done"), "ms": round(ms, 3)}
log(rec); print(rec)
stream_close(sess, qid); sess.close()

print("== C. fetch max=100000 clamps to 5000 ==")
sess = RawSession(HOST, PORT)
st, d, _ = stream_start(sess, chunk=500)
qid = d["queryId"]
st, d, ms = stream_fetch(sess, qid, 100000)
rec = {"section": "C_max_clamp", "status": st, "rowCount": d.get("rowCount"), "fetched": d.get("fetched"),
       "done": d.get("done"), "ms": round(ms, 3)}
log(rec); print(rec)
stream_close(sess, qid); sess.close()

print("== D. early abort: fetch 2 chunks then DELETE, verify gone ==")
sess = RawSession(HOST, PORT)
st, d, _ = stream_start(sess, chunk=500)
qid = d["queryId"]
_, d1, _ = stream_fetch(sess, qid, 500)
_, d2, _ = stream_fetch(sess, qid, 500)
st, del_ms = stream_close(sess, qid)
st_after, body_after, _ = stream_fetch(sess, qid, 500)
st2, q2, q_ms = timed(sess, "POST", f"/api/database/{CONN}/query", {"sql": f"SELECT count(*) AS n FROM pg_stat_activity WHERE datname = '{FIX['db']}' AND state = 'active'"})
rec = {"section": "D_early_abort", "fetched_before_close": d2.get("fetched"), "delete_status": st,
       "delete_ms": round(del_ms, 3), "get_after_delete_status": st_after,
       "get_after_delete_body_head": json.dumps(body_after, ensure_ascii=False)[:200],
       "query_after_status": st2, "query_after": json.loads(q2) if st2 == 200 else q2.decode("utf-8", "replace")[:200],
       "query_after_ms": round(q_ms, 3)}
log(rec); print(rec)
sess.close()

print("== E. pool isolation: 8 open streams (chunk=1) hold all 8 PG pool conns ==")
sess = RawSession(HOST, PORT)
# baseline
b0_st, b0, b0_ms = timed(sess, "POST", f"/api/database/{CONN}/query", {"sql": "SELECT 1 AS one"})
print("baseline query:", b0_st, round(b0_ms, 2), "ms")
ids = []
held = []
t_start = time.perf_counter()
for i in range(8):
    st, d, ms = stream_start(sess, chunk=1)
    if st != 200:
        held.append({"i": i, "status": st, "body": str(d)[:200], "ms": round(ms, 2)})
        break
    ids.append(d["queryId"])
    held.append({"i": i, "status": st, "first_ms": round(ms, 2), "rows": d["rowCount"], "fetched": d["fetched"], "done": d["done"]})
print("opened streams:", len(ids), "in", round(time.perf_counter() - t_start, 2), "s")
# admin connection check (own pool) - use a fresh connection
try:
    ast, ad, ams = query(ADMIN, f"SELECT state, count(*) AS n FROM pg_stat_activity WHERE datname = '{FIX['db']}' GROUP BY state")
except Exception as e:  # noqa: BLE001
    ast, ad, ams = None, {"error": repr(e)}, None
print("pg_stat_activity via admin:", ast, ad if ast == 200 else ad, ams)

# now try a normal query with 5s client timeout
probe = RawSession(HOST, PORT, timeout=5.0)
t0 = time.perf_counter()
try:
    st, body = probe.request("POST", f"/api/database/{CONN}/query", {"sql": "SELECT 1 AS one"}, retry=False)
    blocked_ms = (time.perf_counter() - t0) * 1000
    blocked_result = {"status": st, "body": body[:200].decode("utf-8", "replace"), "completed": True, "ms": round(blocked_ms, 1)}
except Exception as e:  # noqa: BLE001
    blocked_ms = (time.perf_counter() - t0) * 1000
    blocked_result = {"completed": False, "error": repr(e), "ms": round(blocked_ms, 1)}
probe.close()
print("query with 8 streams held:", blocked_result)

# also try a 9th stream start with 5s timeout
probe2 = RawSession(HOST, PORT, timeout=5.0)
t0 = time.perf_counter()
try:
    st, body = probe2.request("POST", f"/api/database/{CONN}/query/stream", {"sql": "SELECT 1 AS one", "chunk": 1}, retry=False)
    ninth = {"status": st, "completed": True, "ms": round((time.perf_counter() - t0) * 1000, 1)}
except Exception as e:  # noqa: BLE001
    ninth = {"completed": False, "error": repr(e), "ms": round((time.perf_counter() - t0) * 1000, 1)}
probe2.close()
print("9th stream start:", ninth)

# release streams and verify recovery
rel = []
for qid in ids:
    try:
        st, ms = stream_close(sess, qid)
        rel.append({"id": qid[-8:], "status": st, "ms": round(ms, 2)})
    except Exception as e:  # noqa: BLE001
        rel.append({"id": qid[-8:], "error": repr(e)})
sess.close()
time.sleep(0.3)
rec_after = query(CONN, "SELECT 1 AS one")
rec = {"section": "E_pool_isolation", "streams_opened": len(ids), "held": held,
       "blocked_query": blocked_result, "ninth_stream": ninth, "released": rel,
       "after_release_status": rec_after[0], "after_release_ms": round(rec_after[2], 2)}
log(rec)
summary_e = rec
print("after release query:", rec_after[0], round(rec_after[2], 2), "ms")

# summary
summ = {"generated_at": datetime.now().astimezone().isoformat(timespec="seconds"),
        "target": "18001", "chunk500_max500": [{"chunks": r["chunks"], "rows": r["rows"], "first_chunk_ms": r["first_chunk_ms"],
                                               "total_ms": r["total_ms"], "chunk_ms": r["chunk_ms"], "zero_chunks": r["zero_chunks"]} for r in chunked_summary],
        "pool_isolation": {"streams_opened": len(ids), "blocked_query": blocked_result, "ninth_stream": ninth,
                           "after_release_ms": round(rec_after[2], 2)}}
(OUT / "summary_18001_chunked.json").write_text(json.dumps(summ, ensure_ascii=False, indent=2), encoding="utf-8")
print("WROTE summary_18001_chunked.json")
