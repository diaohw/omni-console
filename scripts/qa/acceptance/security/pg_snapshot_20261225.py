#!/usr/bin/env python3
# PG 测试库快照（WSL 内运行）：记录基线对象与 qasec_* 临时对象。
# 用法: python3 pg_snapshot_20261225.py <stage>
import subprocess, sys, json, os, datetime

STAGE = sys.argv[1] if len(sys.argv) > 1 else 'before'
RAW = '/mnt/e/Workspace/omni-console/docs/qa/full-sweep-2026-12-25/security/raw'
OUT = os.path.join(RAW, 'pg-snapshot-%s.json' % STAGE)
DSN = 'postgresql://qa_omni:qa_omni_2026_pw@127.0.0.1:5432/qa_omni_db'

def q(sql):
    r = subprocess.run(['psql', DSN, '-t', '-A', '-F', '|', '-c', sql], capture_output=True, text=True)
    return r.stdout.strip(), r.stderr.strip()

seq_out, seq_err = q("SELECT last_value, is_called FROM qa_seq_base")
tbl_out, tbl_err = q("SELECT count(*) FROM qa_tbl")
objs, objs_err = q("""SELECT 'table', tablename FROM pg_tables WHERE schemaname='public'
UNION ALL SELECT 'sequence', sequencename FROM pg_sequences WHERE schemaname='public'
ORDER BY 1,2""")

meta = {
    'stage': STAGE,
    'capturedAt': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'qa_seq_base': {'last_value_is_called': seq_out, 'err': seq_err or None},
    'qa_tbl_count': {'count': tbl_out, 'err': tbl_err or None},
    'public_objects': [l.split('|', 1) for l in objs.splitlines() if l],
}
os.makedirs(RAW, exist_ok=True)
with open(OUT, 'w', encoding='utf-8') as f:
    json.dump(meta, f, ensure_ascii=False, indent=2)
print(json.dumps(meta, ensure_ascii=False, indent=2))
