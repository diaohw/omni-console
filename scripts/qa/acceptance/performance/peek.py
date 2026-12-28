import json, sys
from pathlib import Path

p = Path(__file__).resolve().parent.parents[3] / 'docs/qa/acceptance-2026-12-24/performance/raw/18001_latency_samples.jsonl'
endpoint = sys.argv[1] if len(sys.argv) > 1 else 'query_select1'
n = 0
for line in p.open(encoding='utf-8'):
    r = json.loads(line)
    if r['endpoint'] == endpoint and r['concurrency'] == 1:
        print(r['seq'], r['latency_ms'], r.get('server_elapsed_ms'), r['t_start_ms'])
        n += 1
        if n > 25:
            break
