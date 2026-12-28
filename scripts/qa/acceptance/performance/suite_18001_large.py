"""18001 large-result & streaming suite.

Sections:
  A. plain /query for 1k / 10k / 100k rows (single client, 5 reps each)
  B. server-side limit truncation: query 100k-row SQL with limit=1000
  C. streaming: 100k rows with chunk=500 and chunk=5000; limit=5000 chunk=500;
     default chunk (omitted)
  D. concurrency: 10k query c=3, 100k query c=3, stream 100k c=3 (chunk=5000)

Raw per-run records go to raw/18001_large_runs.jsonl; per-request samples for
the concurrency cells to raw/18001_large_concurrency_samples.jsonl.
"""
import json
import statistics
import time

import numpy as np

from perf_lib import OUT, RAW, now_iso, run_cell, write_summary
from raw_http import RawSession

HOST = "localhost"
PORT = 18001
ST = json.loads((OUT / "fixture_18001.json").read_text(encoding="utf-8"))
CONN = ST["conn_id"]
BASE = f"/api/database/{CONN}"
COLS = "id, label, payload, created_at, amount"


def sql_n(n):
    return f"SELECT {COLS} FROM perf_rows ORDER BY id LIMIT {n}"


RUNS = RAW / "18001_large_runs.jsonl"


def log_run(rec):
    rec["at"] = now_iso()
    with RUNS.open("a", encoding="utf-8") as f:
        f.write(json.dumps(rec, ensure_ascii=False) + "\n")


def do_query(s, n=None, limit=0, sql=None):
    body = {"sql": sql or sql_n(n), "limit": limit}
    t0 = time.perf_counter()
    status, data = s.request("POST", BASE + "/query", json_body=body)
    t_recv = time.perf_counter()
    rec = {"kind": "query", "n": n, "limit": limit, "status": status,
           "bytes": len(data), "latency_ms": round((t_recv - t0) * 1000, 3)}
    if status == 200:
        t1 = time.perf_counter()
        j = json.loads(data)
        rec["parse_ms"] = round((time.perf_counter() - t1) * 1000, 3)
        rec["row_count"] = j.get("rowCount")
        rec["rows_len"] = len(j.get("rows", []))
        rec["server_elapsed_ms"] = j.get("elapsedMs")
    else:
        rec["error"] = data[:200].decode("utf-8", "replace")
    rec["total_ms_incl_parse"] = round((time.perf_counter() - t0) * 1000, 3)
    return rec


def stream_once(chunk=None, limit=100000, n=100000, sql=None, session=None):
    s = session or RawSession(HOST, PORT)
    own = session is None
    body = {"sql": sql or sql_n(n), "limit": limit}
    if chunk is not None:
        body["chunk"] = chunk
    t0 = time.perf_counter()
    status, data = s.request("POST", BASE + "/query/stream", json_body=body)
    t_first = time.perf_counter()
    rec = {"kind": "stream", "chunk_req": chunk, "limit": limit, "n": n, "status": status,
           "first_chunk_ms": round((t_first - t0) * 1000, 3),
           "first_chunk_bytes": len(data)}
    if status != 200:
        rec["error"] = data[:300].decode("utf-8", "replace")
        if own:
            s.close()
        return rec
    j = json.loads(data)
    first_rows = len(j.get("rows") or [])
    rec["query_id"] = j.get("queryId")
    rec["chunk_rows"] = first_rows
    rec["first_fetched"] = j.get("fetched")
    rec["first_row_count"] = j.get("rowCount")
    rec["first_done"] = j.get("done")
    rec["first_elapsedMs"] = j.get("elapsedMs")
    chunks = [{"i": 0, "ms": rec["first_chunk_ms"], "bytes": len(data), "rows": first_rows,
               "fetched": j.get("fetched"), "done": j.get("done"), "elapsedMs": j.get("elapsedMs")}]
    total_rows = first_rows
    total_bytes = len(data)
    done = bool(j.get("done"))
    while not done:
        qid = j.get("queryId")
        tc = time.perf_counter()
        st, d = s.request("GET", f"{BASE}/query/{qid}?max=5000")
        ms = (time.perf_counter() - tc) * 1000
        if st != 200:
            rec["error"] = f"fetch status {st}: {d[:200].decode('utf-8', 'replace')}"
            break
        j = json.loads(d)
        rows = len(j.get("rows") or [])
        total_rows += rows
        total_bytes += len(d)
        done = bool(j.get("done"))
        chunks.append({"i": len(chunks), "ms": round(ms, 3), "bytes": len(d), "rows": rows,
                       "fetched": j.get("fetched"), "done": done, "elapsedMs": j.get("elapsedMs")})
        if len(chunks) > 3000:
            rec["error"] = "too many chunks"
            break
    rec.update({
        "total_ms": round((time.perf_counter() - t0) * 1000, 3),
        "rows_received": total_rows,
        "total_bytes": total_bytes,
        "chunks": len(chunks),
        "done": done,
        "chunk_ms_min": round(min(c["ms"] for c in chunks), 3),
        "chunk_ms_p50": round(float(np.percentile([c["ms"] for c in chunks], 50)), 3),
        "chunk_ms_p95": round(float(np.percentile([c["ms"] for c in chunks], 95)), 3),
        "chunk_ms_max": round(max(c["ms"] for c in chunks), 3),
        "chunks_detail": chunks if len(chunks) <= 30 else "omitted(>30)",
    })
    if own:
        s.close()
    return rec


def main():
    s = RawSession(HOST, PORT)

    # warm the dev/prod pool & page cache
    do_query(s, 1000)
    do_query(s, 10000)
    do_query(s, 100000)

    print("== A. plain /query large result ==")
    for n in (1000, 10000, 100000):
        for rep in range(5):
            r = do_query(s, n)
            r["section"] = "A_query_large"; r["rep"] = rep
            log_run(r)
            print(f"query {n} rep{rep}: {r['latency_ms']}ms total={r['total_ms_incl_parse']}ms "
                  f"bytes={r['bytes']} rows={r.get('row_count')} elapsedMs={r.get('server_elapsed_ms')}", flush=True)

    print("== B. limit truncation ==")
    for rep in range(3):
        r = do_query(s, None, limit=1000, sql=f"SELECT {COLS} FROM perf_rows ORDER BY id")
        r["section"] = "B_limit"; r["rep"] = rep
        log_run(r)
        print("limit=1000:", r["latency_ms"], "bytes", r["bytes"], "rows", r.get("row_count"), r.get("rows_len"), flush=True)

    print("== C. streaming ==")
    stream_cases = [
        ("stream_100k_chunk500", {"chunk": 500}),
        ("stream_100k_chunk5000", {"chunk": 5000}),
        ("stream_limit5000_chunk500", {"chunk": 500, "limit": 5000}),
        ("stream_100k_default_chunk", {}),
        ("stream_100k_chunk10000_clamp", {"chunk": 10000}),
    ]
    for name, kw in stream_cases:
        r = stream_once(**kw)
        r["section"] = "C_stream"; r["case"] = name
        log_run(r)
        print(name, {k: r.get(k) for k in ("first_chunk_ms", "total_ms", "rows_received", "chunks", "done",
                                            "chunk_rows", "first_row_count", "total_bytes", "chunk_ms_p50",
                                            "chunk_ms_max", "error")}, flush=True)

    print("== D. concurrency ==")
    rows = []

    def q_call(n):
        def call(sess):
            st, data = sess.request("POST", BASE + "/query", json_body={"sql": sql_n(n), "limit": 0})
            ok = st == 200
            rec = {"status": st, "bytes": len(data), "ok": ok}
            if ok:
                j = json.loads(data)
                rec["rowcount"] = j.get("rowCount")
                rec["server_elapsed_ms"] = j.get("elapsedMs")
                rec["ok"] = rec["rowcount"] == n
            else:
                rec["err"] = data[:160].decode("utf-8", "replace")
            return rec
        return call

    for n in (10000, 100000):
        c = 3
        cap = 12 if n == 10000 else 6
        su, row = run_cell("18001_large_concurrency", f"query_{n}_rows", q_call(n), c,
                           max_requests=cap, max_duration=60.0, warmup=1,
                           session_factory=lambda: RawSession(HOST, PORT, timeout=300))
        rows.append(row)
    write_summary("18001_large_concurrency", rows)

    # streaming concurrency: 3 parallel stream 100k/5000 clients
    import threading
    outs = []
    lock = threading.Lock()

    def w(i):
        r = stream_once(chunk=5000)
        with lock:
            outs.append(r)

    t0 = time.perf_counter()
    ths = [threading.Thread(target=w, args=(i,)) for i in range(3)]
    for t in ths: t.start()
    for t in ths: t.join()
    wall = time.perf_counter() - t0
    for i, r in enumerate(outs):
        r.update({"section": "D_stream_concurrency", "c": 3, "worker": i, "wall_s": round(wall, 3)})
        log_run(r)
    print("stream c=3:", [(r.get("total_ms"), r.get("rows_received"), r.get("chunks"), r.get("error")) for r in outs], flush=True)

    s.close()


if __name__ == "__main__":
    main()
