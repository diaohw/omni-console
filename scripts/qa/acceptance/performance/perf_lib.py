"""Shared load-generation and statistics helpers for the performance acceptance suite.

Every request sample is recorded (JSONL); aggregates are written as JSON + CSV.
Latency is measured client-side with time.perf_counter around one HTTP round trip
on a persistent requests.Session (keep-alive), i.e. it includes connection
pool bookkeeping, request serialization, server time, and response body read.
"""
from __future__ import annotations

import csv
import itertools
import json
import math
import threading
import time
from datetime import datetime, timezone, timedelta
from pathlib import Path

import numpy as np
import requests

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
OUT = ROOT / "docs" / "qa" / "acceptance-2026-12-24" / "performance"
RAW = OUT / "raw"
RAW.mkdir(parents=True, exist_ok=True)
TZ = timezone(timedelta(hours=8))


def now_iso() -> str:
    return datetime.now(TZ).isoformat(timespec="seconds")


def epoch_ms() -> int:
    return int(time.time() * 1000)


def pct(vals, q):
    if not vals:
        return None
    return float(np.percentile(vals, q))


def summarize(samples, wall_s, concurrency):
    """Aggregate a list of sample dicts into distribution statistics."""
    n = len(samples)
    ok = [s for s in samples if s.get("ok")]
    err = [s for s in samples if not s.get("ok")]
    lat_all = sorted(s["latency_ms"] for s in ok)
    out = {
        "concurrency": concurrency,
        "requests": n,
        "ok": len(ok),
        "errors": len(err),
        "error_rate_pct": round(100.0 * len(err) / n, 3) if n else None,
        "wall_s": round(wall_s, 3),
        "throughput_rps": round(n / wall_s, 2) if wall_s else None,
        "ok_throughput_rps": round(len(ok) / wall_s, 2) if wall_s else None,
    }
    if lat_all:
        out.update({
            "latency_ms_min": round(lat_all[0], 3),
            "latency_ms_mean": round(float(np.mean(lat_all)), 3),
            "latency_ms_p50": round(pct(lat_all, 50), 3),
            "latency_ms_p90": round(pct(lat_all, 90), 3),
            "latency_ms_p95": round(pct(lat_all, 95), 3),
            "latency_ms_p99": round(pct(lat_all, 99), 3),
            "latency_ms_max": round(lat_all[-1], 3),
            "latency_ms_std": round(float(np.std(lat_all)), 3),
        })
    b = [s.get("bytes", 0) for s in ok]
    if b:
        out["bytes_avg"] = round(float(np.mean(b)), 1)
        out["bytes_max"] = max(b)
        out["bytes_total"] = sum(b)
    rc = [s.get("rowcount") for s in ok if s.get("rowcount") is not None]
    if rc:
        out["rowcount_min"] = min(rc)
        out["rowcount_max"] = max(rc)
    err_kinds = {}
    for s in err:
        k = f'{s.get("status")}:{s.get("err", "")[:80]}'
        err_kinds[k] = err_kinds.get(k, 0) + 1
    if err_kinds:
        out["error_kinds"] = dict(sorted(err_kinds.items(), key=lambda kv: -kv[1])[:8])
    return out


class Sampler(threading.Thread):
    """Background sampler: wall-clock + optional PowerShell Get-Counter scrape."""

    def __init__(self, name, func, interval=1.0):
        super().__init__(daemon=True)
        self.name = name
        self.func = func
        self.interval = interval
        self.samples = []
        self._stop = threading.Event()

    def run(self):
        while not self._stop.is_set():
            t0 = time.time()
            try:
                v = self.func()
                self.samples.append({"t": round(t0, 3), "value": v})
            except Exception as e:  # noqa: BLE001
                self.samples.append({"t": round(t0, 3), "error": str(e)[:200]})
            self._stop.wait(self.interval)

    def stop(self):
        self._stop.set()
        self.join(timeout=10)
        return self.samples


def run_cell(suite, endpoint, call, concurrency, max_requests=2000, max_duration=20.0,
             warmup=2, session_factory=None, meta=None):
    """Run a closed-loop concurrency cell.

    call(session) -> dict with at least: status, bytes, ok; optional rowcount, server_elapsed_ms, err.
    Workers each use their own requests.Session (own keep-alive pool).
    """
    sf = session_factory or (lambda: requests.Session())
    for _ in range(warmup):
        s = sf()
        try:
            call(s)
        finally:
            s.close()

    counter = itertools.count()
    stop_evt = threading.Event()
    start_evt = threading.Event()
    samples = []
    lock = threading.Lock()

    def worker(wid):
        s = sf()
        try:
            start_evt.wait()
            while not stop_evt.is_set():
                if time.perf_counter() - t0 >= max_duration:
                    break
                i = next(counter)
                if i >= max_requests:
                    break
                ts = epoch_ms()
                t1 = time.perf_counter()
                rec = {"suite": suite, "endpoint": endpoint, "concurrency": concurrency,
                       "worker": wid, "seq": i, "t_start_ms": ts}
                try:
                    r = call(s)
                    rec.update(r)
                except requests.exceptions.Timeout as e:
                    rec.update({"ok": False, "status": 0, "bytes": 0, "err": "client_timeout:" + str(e)[:120]})
                except Exception as e:  # noqa: BLE001
                    rec.update({"ok": False, "status": 0, "bytes": 0, "err": type(e).__name__ + ":" + str(e)[:120]})
                rec["latency_ms"] = round((time.perf_counter() - t1) * 1000.0, 3)
                if meta:
                    rec.update(meta)
                with lock:
                    samples.append(rec)
        finally:
            s.close()

    threads = [threading.Thread(target=worker, args=(w,), daemon=True) for w in range(concurrency)]
    t0 = time.perf_counter()
    for th in threads:
        th.start()
    start_evt.set()
    for th in threads:
        th.join()
    wall = time.perf_counter() - t0
    stop_evt.set()
    for th in threads:
        th.join(timeout=5)

    s = summarize(samples, wall, concurrency)
    s.update({"suite": suite, "endpoint": endpoint})
    s["started_at"] = now_iso()
    row = {"suite": suite, "endpoint": endpoint, "concurrency": concurrency}
    row.update({k: v for k, v in s.items() if k not in ("error_kinds",)})
    if "error_kinds" in s:
        row["error_kinds"] = json.dumps(s["error_kinds"], ensure_ascii=False)

    rawf = RAW / f"{suite}_samples.jsonl"
    with rawf.open("a", encoding="utf-8") as f:
        for r in samples:
            f.write(json.dumps(r, ensure_ascii=False) + "\n")
    print(f"[{suite}] {endpoint} c={concurrency}: n={s['requests']} ok={s['ok']} err={s['errors']} "
          f"p50={s.get('latency_ms_p50')} p95={s.get('latency_ms_p95')} p99={s.get('latency_ms_p99')} "
          f"max={s.get('latency_ms_max')} rps={s['throughput_rps']} bytes_avg={s.get('bytes_avg')}", flush=True)
    return s, row


def write_summary(suite, rows, header=None):
    """Write aggregate JSON + CSV for a suite (idempotent append-by-endpoint)."""
    jpath = OUT / f"summary_{suite}.json"
    cpath = OUT / f"summary_{suite}.csv"
    if jpath.exists():
        old = json.loads(jpath.read_text(encoding="utf-8"))
        if isinstance(old, dict) and "rows" in old:
            oldrows = old["rows"]
        else:
            oldrows = old
    else:
        oldrows = []
    key = lambda r: (r.get("suite"), r.get("endpoint"), r.get("concurrency"))
    merged = {key(r): r for r in oldrows}
    for r in rows:
        merged[key(r)] = r
    merged_rows = list(merged.values())
    payload = {"suite": suite, "generated_at": now_iso(), "rows": merged_rows}
    jpath.write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")
    cols = header or ["suite", "endpoint", "concurrency", "requests", "ok", "errors", "error_rate_pct",
                      "wall_s", "throughput_rps", "latency_ms_min", "latency_ms_mean", "latency_ms_p50",
                      "latency_ms_p90", "latency_ms_p95", "latency_ms_p99", "latency_ms_max",
                      "latency_ms_std", "bytes_avg", "bytes_max", "bytes_total", "rowcount_min",
                      "rowcount_max", "error_kinds", "started_at"]
    with cpath.open("w", encoding="utf-8-sig", newline="") as f:
        w = csv.DictWriter(f, fieldnames=cols, extrasaction="ignore")
        w.writeheader()
        for r in merged_rows:
            rr = dict(r)
            if isinstance(rr.get("error_kinds"), dict):
                rr["error_kinds"] = json.dumps(rr["error_kinds"], ensure_ascii=False)
            w.writerow(rr)
    print(f"wrote {jpath.name} and {cpath.name} ({len(merged_rows)} rows)", flush=True)
    return merged_rows
