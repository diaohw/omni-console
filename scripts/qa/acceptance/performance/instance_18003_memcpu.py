"""Local temporary OmniConsole instance on 127.0.0.1:18003 to measure process
memory / CPU before-after (18000 and 18001 processes are not readable from this
Windows sandbox).  Same binary as 18000; isolated SQLite store in a temp dir.
After the run the process is stopped and its temp SQLite files removed.

Measurements: RSS/private/peak working set + CPU user/system around
  - idle after start
  - 200 sequential SELECT 1
  - 3 x 100000-row query (18.9 MB JSON each)
  - settle (GC) windows
Also creates one PG connection to the same fixture database used by 18001.
"""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import time
from datetime import datetime
from pathlib import Path

import psutil
import requests

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]
OUT = ROOT / "docs/qa/acceptance-2026-12-24/performance"
TMP = OUT / "raw/instance_18003"
TMP.mkdir(parents=True, exist_ok=True)
EXE = ROOT / "engine/bin/omni-engine-server.exe"
BASE = "http://127.0.0.1:18003"
SQL100K = "SELECT id, label, payload, created_at, amount FROM perf_rows ORDER BY id"

FIX = json.loads((OUT / "fixture_18001.json").read_text(encoding="utf-8"))
DBNAME = FIX["db"]

samples = []


def snap(p, label, extra=None):
    mi = p.memory_info()
    try:
        full = p.memory_full_info()._asdict()
    except Exception:  # noqa: BLE001
        full = {}
    ct = p.cpu_times()
    rec = {"label": label, "ts": datetime.now().astimezone().isoformat(timespec="milliseconds"),
           "rss_mb": round(mi.rss / 1048576, 1), "vms_mb": round(mi.vms / 1048576, 1),
           "peak_wset_mb": round(getattr(mi, "peak_wset", 0) / 1048576, 1),
           "private_mb": round(getattr(mi, "private", 0) / 1048576, 1),
           "cpu_user_s": round(ct.user, 3), "cpu_system_s": round(ct.system, 3),
           "threads": p.num_threads()}
    if full:
        rec["uss_mb"] = round(full.get("uss", 0) / 1048576, 1)
    if extra:
        rec.update(extra)
    samples.append(rec)
    print("SNAP", rec, flush=True)
    return rec


def main():
    for f in (TMP / "omni.db",):
        if f.exists():
            f.unlink()
    stdout = open(TMP / "instance_stdout.log", "w", encoding="utf-8")
    stderr = open(TMP / "instance_stderr.log", "w", encoding="utf-8")
    args = [str(EXE), "--config", str(TMP / "config.toml"), "--addr", "127.0.0.1:18003",
            "--mode", "standalone", "--store", "sqlite", "--store-dsn", str(TMP / "omni.db")]
    proc = subprocess.Popen(args, cwd=str(ROOT), stdout=stdout, stderr=stderr)
    print("started pid", proc.pid, flush=True)
    try:
        p = psutil.Process(proc.pid)
        t0 = time.time()
        up = False
        while time.time() - t0 < 45:
            if proc.poll() is not None:
                raise RuntimeError("instance exited early: " + (TMP / "instance_stderr.log").read_text(encoding="utf-8", errors="replace")[-1000:])
            try:
                if requests.get(BASE + "/healthz", timeout=1).status_code == 200:
                    up = True
                    break
            except Exception:  # noqa: BLE001
                pass
            time.sleep(0.25)
        if not up:
            raise RuntimeError("instance did not become healthy in 45s")
        print("healthy after", round(time.time() - t0, 2), "s", flush=True)
        time.sleep(1.5)
        snap(p, "idle_after_start")

        # create PG connection to the fixture database
        payload = {"name": "local-mem-test", "category": "database", "type": "postgresql",
                   "host": "127.0.0.1", "port": 5432, "user": "postgres", "password": "postgres",
                   "database": DBNAME}
        r = requests.post(BASE + "/api/connections", json=payload, timeout=20)
        print("create conn:", r.status_code, r.text[:200], flush=True)
        cid = r.json().get("id") if r.status_code == 200 else None
        snap(p, "after_conn_create")

        s = requests.Session()
        # warm to establish pg pool
        rr = s.post(BASE + f"/api/database/{cid}/query", json={"sql": "SELECT 1 AS one", "limit": 10}, timeout=30)
        print("warm query:", rr.status_code, rr.text[:100], flush=True)

        c0 = p.cpu_times()
        r0 = snap(p, "before_200_small")
        t1 = time.perf_counter()
        for i in range(200):
            rr = s.post(BASE + f"/api/database/{cid}/query", json={"sql": "SELECT 1 AS one", "limit": 10}, timeout=30)
            assert rr.status_code == 200, rr.text[:100]
        wall = time.perf_counter() - t1
        c1 = p.cpu_times()
        snap(p, "after_200_small", {"wall_s": round(wall, 2),
                                    "cpu_user_delta_s": round(c1.user - c0.user, 3),
                                    "cpu_system_delta_s": round(c1.system - c0.system, 3)})
        print("200 small: wall", round(wall, 2), "s avg", round(wall / 200 * 1000, 2), "ms", flush=True)

        # big result 100k x3 with memory snapshots
        for rep in range(3):
            c_b = p.cpu_times()
            before = snap(p, f"before_big_{rep}")
            t1 = time.perf_counter()
            rr = s.post(BASE + f"/api/database/{cid}/query", json={"sql": SQL100K, "limit": 0}, timeout=120)
            ms = (time.perf_counter() - t1) * 1000
            c_a = p.cpu_times()
            snap(p, f"after_big_{rep}", {"ms": round(ms, 1), "bytes": len(rr.content),
                                          "cpu_user_delta_s": round(c_a.user - c_b.user, 3),
                                          "cpu_system_delta_s": round(c_a.system - c_b.system, 3)})
            print("big", rep, rr.status_code, len(rr.content), round(ms, 1), "ms", flush=True)
            # let GC / pools settle and see whether RSS returns
            time.sleep(2.0)
            snap(p, f"settle_2s_after_big_{rep}")

        s.close()
        snap(p, "final")
    finally:
        try:
            proc.terminate()
            try:
                proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=5)
        except Exception as e:  # noqa: BLE001
            print("stop error", e, flush=True)
        stdout.close(); stderr.close()

    (OUT / "summary_instance_18003_memcpu.json").write_text(
        json.dumps({"generated_at": datetime.now().astimezone().isoformat(timespec="seconds"),
                    "binary": str(EXE), "base": BASE, "samples": samples}, ensure_ascii=False, indent=2),
        encoding="utf-8")
    print("wrote summary_instance_18003_memcpu.json", flush=True)
    # leave the SQLite test db for now (removed after report); keep logs
    print("instance db size MB:", round((TMP / "omni.db").stat().st_size / 1048576, 2) if (TMP / "omni.db").exists() else None)


if __name__ == "__main__":
    main()
