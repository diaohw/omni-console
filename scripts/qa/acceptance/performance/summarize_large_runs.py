"""Aggregate raw/18001_large_runs.jsonl into summary_18001_large.{json,csv}."""
from __future__ import annotations

import csv
import json
from collections import defaultdict
from datetime import datetime
from pathlib import Path
from statistics import median

OUT = Path(__file__).resolve().parents[4] / "docs/qa/acceptance-2026-12-24/performance"
rows = [json.loads(l) for l in open(OUT / "raw/18001_large_runs.jsonl", encoding="utf-8") if l.strip()]


def pct(vals, p):
    s = sorted(vals)
    if not s:
        return None
    k = (len(s) - 1) * p
    lo, hi = int(k), min(int(k) + 1, len(s) - 1)
    return round(s[lo] + (s[hi] - s[lo]) * (k - lo), 3)


def stats(vals):
    vals = [v for v in vals if isinstance(v, (int, float))]
    return {"n": len(vals), "min": round(min(vals), 3), "median": round(median(vals), 3),
            "p95": pct(vals, 0.95), "max": round(max(vals), 3)}


groups = defaultdict(list)
for r in rows:
    sec = r.get("section")
    if sec == "A_query_large":
        groups[f"A_query_large_n{r['n']}"].append(r)
    elif sec == "B_limit":
        groups["B_limit_no_sql_limit_api_limit_1000"].append(r)
    elif sec == "C_stream":
        key = f"C_stream_{r.get('case')}"
        groups[key].append(r)
    elif sec == "D_stream_concurrency":
        groups["D_stream_concurrency_c3"].append(r)

summary = {"generated_at": datetime.now().astimezone().isoformat(timespec="seconds"), "groups": {}}
for k, g in groups.items():
    s = {"runs": len(g)}
    for f in ("latency_ms", "parse_ms", "server_elapsed_ms", "total_ms_incl_parse",
              "first_chunk_ms", "total_ms", "bytes", "chunks"):
        vals = [r.get(f) for r in g if r.get(f) is not None]
        if vals:
            s[f] = stats(vals)
    summary["groups"][k] = s

# flat csv: one row per raw run
with open(OUT / "summary_18001_large.csv", "w", newline="", encoding="utf-8-sig") as f:
    keys = ["section", "case", "rep", "n", "limit", "chunk_req", "chunk", "status", "row_count", "rows_len", "bytes",
            "latency_ms", "parse_ms", "server_elapsed_ms", "total_ms_incl_parse", "first_chunk_ms",
            "total_ms", "chunks"]
    w = csv.DictWriter(f, fieldnames=keys, extrasaction="ignore")
    w.writeheader()
    for r in rows:
        w.writerow({k: r.get(k) for k in keys})
(OUT / "summary_18001_large.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")
print(json.dumps(summary, ensure_ascii=False, indent=1))
