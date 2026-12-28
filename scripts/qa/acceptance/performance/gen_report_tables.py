"""Generate markdown latency tables from the CSV summaries (stdout only)."""
import csv
from pathlib import Path

OUT = Path(__file__).resolve().parents[4] / "docs/qa/acceptance-2026-12-24/performance"


def load(name):
    rows = list(csv.DictReader(open(OUT / name, encoding="utf-8-sig")))
    eps = []
    for r in rows:
        if r["endpoint"] not in eps:
            eps.append(r["endpoint"])
    return rows, eps


rows, eps = load("summary_18001_latency.csv")
print("### 18001 latency")
print("| 端点 | c=1 p50 / p95 / p99 ms | c=10 p50 / p95 / p99 ms | c=30 p50 / p95 / p99 ms | RPS c1 / c10 / c30 |")
print("|---|---|---|---|---|")
for e in eps:
    z = sorted([r for r in rows if r["endpoint"] == e], key=lambda x: int(x["concurrency"]))
    def t(r):
        return f"{float(r['latency_ms_p50']):.2f} / {float(r['latency_ms_p95']):.2f} / {float(r['latency_ms_p99']):.2f}"
    print(f"| {e} | " + " | ".join(t(r) for r in z) + " | " + " / ".join(f"{float(r['throughput_rps']):.0f}" for r in z) + " |")

print("\n### 18000 raw")
rows, eps = load("summary_18000_baseline_raw.csv")
for e in eps:
    z = sorted([r for r in rows if r["endpoint"] == e], key=lambda x: int(x["concurrency"]))
    print(e + " ; " + "; ".join(
        f"c{r['concurrency']}: p50 {r['latency_ms_p50']} p95 {r['latency_ms_p95']} p99 {r['latency_ms_p99']} rps {r['throughput_rps']} n={r['requests']}"
        for r in z))
