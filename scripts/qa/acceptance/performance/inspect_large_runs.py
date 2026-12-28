import json
from pathlib import Path

p = Path(__file__).resolve().parent.parents[3] / 'docs/qa/acceptance-2026-12-24/performance/raw/18001_large_runs.jsonl'
for line in p.open(encoding='utf-8'):
    r = json.loads(line)
    if r.get('section') == 'B_limit':
        print('B_limit:', {k: r.get(k) for k in ('latency_ms', 'server_elapsed_ms', 'row_count', 'bytes')})
    if r.get('section') == 'C_stream':
        print('\nSTREAM', r.get('case'), 'chunks', r.get('chunks'), 'done', r.get('done'))
        d = r.get('chunks_detail')
        if isinstance(d, list):
            for c in d[:4] + [{'...': '...'}] + d[-4:]:
                print('  ', c)
