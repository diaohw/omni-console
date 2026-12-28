#!/usr/bin/env python3
# 捕获 cluster 元数据库一致性快照（WSL 内运行，python3 即可）。
# 用法: python3 snapshot_capture_20261225.py <stage>
#   stage: before | after-main | after-cleanup
# 源库 /tmp/omni-accept/cluster/omni.db，备份到 /mnt/e/.../raw/snapshot-<stage>.db，并写元数据 JSON。
import sqlite3, sys, os, json, time, datetime

STAGE = sys.argv[1] if len(sys.argv) > 1 else 'before'
SRC = '/tmp/omni-accept/cluster/omni.db'
RAW = '/mnt/e/Workspace/omni-console/docs/qa/full-sweep-2026-12-25/security/raw'
DST = os.path.join(RAW, 'snapshot-%s.db' % STAGE)
META = os.path.join(RAW, 'snapshot-%s-meta.json' % STAGE)

os.makedirs(RAW, exist_ok=True)
src = sqlite3.connect('file:%s?mode=ro' % SRC, uri=True)
dst = sqlite3.connect(DST)
src.backup(dst)
dst.commit()

integrity = dst.execute('PRAGMA integrity_check').fetchone()[0]

tables = [r[0] for r in dst.execute("select name from sqlite_master where type='table' order by 1")]
counts = {}
for t in tables:
    counts[t] = dst.execute('SELECT count(*) FROM "%s"' % t).fetchone()[0]

audit = [dict(zip(['id', 'time', 'user', 'action', 'detail'], r))
         for r in dst.execute('SELECT id, time, user, action, detail FROM audit ORDER BY id')]
audit_actions = {}
for a in audit:
    audit_actions[a['action']] = audit_actions.get(a['action'], 0) + 1
audit_users = sorted({a['user'] for a in audit})

safety_tokens = [dict(zip(['kind', 'token', 'conn_id', 'action', 'fingerprint', 'risk', 'reason', 'expires_at'], r))
                 for r in dst.execute('SELECT kind, token, conn_id, action, fingerprint, risk, reason, expires_at FROM safety_token')]
now = int(time.time())
expired = [t for t in safety_tokens if t['expires_at'] <= now]

sessions = [dict(zip(['token', 'username', 'created_at', 'expires_at', 'last_seen'], r))
            for r in dst.execute('SELECT token, username, created_at, expires_at, last_seen FROM session')]
session_users = sorted({s['username'] for s in sessions})

prefs = [dict(zip(['user_id', 'key', 'value', 'updated_at'], r))
         for r in dst.execute('SELECT user_id, key, value, updated_at FROM user_pref')]
pref_users = sorted({p['user_id'] for p in prefs})

users = [dict(zip(['id', 'username', 'role', 'created_at'], r))
         for r in dst.execute('SELECT id, username, role, created_at FROM user ORDER BY username')]

conns = [dict(zip(['id', 'name', 'category', 'type', 'host', 'port', 'user', 'read_only', 'database'], r))
         for r in dst.execute('SELECT id, name, category, type, host, port, user, read_only, database FROM connection ORDER BY name')]
db_conns = dst.execute('SELECT count(*) FROM db_connection').fetchone()[0]

meta = {
    'stage': STAGE,
    'capturedAt': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'sourceDb': SRC,
    'integrity_check': integrity,
    'counts': counts,
    'audit': {'total': len(audit), 'actions': audit_actions, 'users': audit_users},
    'safety_tokens': {'total': len(safety_tokens), 'expired': len(expired), 'rows': safety_tokens},
    'sessions': {'total': len(sessions), 'users': session_users},
    'prefs': {'total': len(prefs), 'user_ids': pref_users},
    'users': users,
    'connections': conns,
    'db_connection_count': db_conns,
}
with open(META, 'w', encoding='utf-8') as f:
    json.dump(meta, f, ensure_ascii=False, indent=2)
dst.close()
src.close()
print(json.dumps({'stage': STAGE, 'integrity': integrity, 'counts': counts,
                  'audit': audit_actions, 'safety_tokens': len(safety_tokens),
                  'sessions': session_users, 'prefs': pref_users, 'users': [u['username'] for u in users]}, ensure_ascii=False, indent=2))
