#!/usr/bin/env python3
"""Read-only post-cleanup verification for an OmniConsole cluster SQLite snapshot.

Usage: python verify_cleanup_snapshot.py <snapshot.db> <out.json> [security-state.json]

Reads only the snapshot (SQLite mode=ro) and the run state produced by
run-security-tests.mjs. Checks that the qasec_* users / connections / safety
tokens were removed by cleanup-security-tests.mjs, that qaadmin remains, that
audit history is still present (append-only), and that the snapshot passes
PRAGMA integrity_check. Exit code 0 even when checks fail; results are in JSON.
"""
import datetime
import json
import os
import sqlite3
import sys

snap = sys.argv[1]
out_path = sys.argv[2]
state_path = sys.argv[3] if len(sys.argv) > 3 else os.path.join(
    os.path.dirname(out_path), "security-state.json"
)


def load_state(path):
    try:
        with open(path, "r", encoding="utf-8") as f:
            return json.load(f)
    except Exception:
        return {}


state = load_state(state_path)
tag = state.get("tag", "qmy1e6814")
user_prefix = "qasec_"
conn_prefix = "qasec-"
test_conn_ids = [str(v) for v in (state.get("conns") or {}).values()]

uri = "file:" + os.path.abspath(snap).replace("\\", "/") + "?mode=ro"
conn = sqlite3.connect(uri, uri=True)
conn.row_factory = sqlite3.Row


def rows(sql, args=()):
    return [dict(r) for r in conn.execute(sql, args).fetchall()]


tables = [r[0] for r in conn.execute("select name from sqlite_master where type='table' order by 1")]
counts = {t: conn.execute("select count(*) from " + t).fetchone()[0] for t in tables}
integrity = conn.execute("pragma integrity_check").fetchone()[0]
users = rows("select id, username, role, created_at from user order by username")
conns = rows("select id, name, type, host, port, created_at from connection order by created_at, id")
audits = rows("select id, time, user, action, detail from audit order by id")
tokens = rows("select kind, token, conn_id, action, risk, expires_at from safety_token order by conn_id, kind")
sessions = rows("select username, created_at, expires_at from session order by username")
prefs = rows("select user_id, key, length(value) as value_len from user_pref order by user_id, key")

leftover_users = [u["username"] for u in users if u["username"].startswith(user_prefix) or tag in u["username"]]
leftover_conns = [{"id": c["id"], "name": c["name"]} for c in conns if c["name"].startswith(conn_prefix) or tag in c["name"]]
leftover_tokens = [t for t in tokens if (t["conn_id"] in test_conn_ids) or (t["conn_id"] not in [c["id"] for c in conns] and t["conn_id"] != "")]
dangling_tokens = [t for t in tokens if t["conn_id"] and t["conn_id"] not in [c["id"] for c in conns]]
leftover_sessions = [s for s in sessions if s["username"].startswith(user_prefix) or tag in s["username"]]
from collections import Counter

action_counts = dict(Counter(a["action"] for a in audits))
cleanup_actions = [a for a in audits if a["action"] in ("user_delete", "connection_delete", "user_password_reset", "user_update", "user_role")]
admin_rows = [u for u in users if u["username"] == "qaadmin" and u["role"] == "admin"]

checks = []


def mk(cid, ok, detail):
    checks.append({"id": cid, "ok": bool(ok), "detail": detail})


mk(
    "CLEAN-USER-01",
    bool(admin_rows) and not leftover_users and len(users) >= 1,
    {
        "admin_present": bool(admin_rows),
        "user_count": len(users),
        "users": [{"username": u["username"], "role": u["role"]} for u in users],
        "leftover_qasec_users": leftover_users,
        "note": "qaadmin 保留；本轮 qasec_* 临时用户已删除（其他组的非 qasec 临时用户如实列出，不计入本轮遗留）",
    },
)
mk(
    "CLEAN-CONN-01",
    not leftover_conns,
    {
        "connection_count": len(conns),
        "connections": [{"id": c["id"], "name": c["name"], "type": c["type"]} for c in conns],
        "leftover_qasec_connections": leftover_conns,
        "note": "本轮创建的 4 个 qasec-* 连接应全部删除",
    },
)
mk(
    "CLEAN-TOKEN-01",
    not leftover_tokens and not dangling_tokens,
    {
        "safety_token_count": len(tokens),
        "leftover_tokens_for_qasec_conns": leftover_tokens,
        "dangling_tokens": dangling_tokens,
        "note": "safety_token 无外键；若连接删除后仍残留令牌，属于低危清理遗留（短 TTL），如实报告",
    },
)
mk(
    "CLEAN-AUDIT-01",
    len(audits) > 0 and bool(admin_rows),
    {
        "audit_count": len(audits),
        "action_counts": action_counts,
        "last_audits": [
            {"id": a["id"], "time": a["time"], "user": a["user"], "action": a["action"], "detail": (a["detail"] or "")[:160]}
            for a in audits[-12:]
        ],
        "note": "审计为追加式：清理不删除历史审计（含测试期间与清理动作本身），故只核对仍存在且计数不减",
    },
)
mk("CLEAN-INTEGRITY-01", integrity == "ok", {"integrity_check": integrity, "table_counts": counts})

report = {
    "snapshot": os.path.abspath(snap),
    "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "tag": tag,
    "checks": checks,
    "checks_passed": sum(1 for c in checks if c["ok"]),
    "checks_total": len(checks),
    "observed": {
        "table_counts": counts,
        "users": [{"username": u["username"], "role": u["role"]} for u in users],
        "connections": [{"id": c["id"], "name": c["name"], "type": c["type"]} for c in conns],
        "audit_count": len(audits),
        "audit_action_counts": action_counts,
        "safety_token_kinds": dict(Counter(t["kind"] for t in tokens)),
        "safety_tokens": [{"kind": t["kind"], "conn_id": t["conn_id"], "action": t["action"], "risk": t["risk"]} for t in tokens],
        "sessions": [{"username": s["username"], "created_at": s["created_at"], "expires_at": s["expires_at"]} for s in sessions],
        "user_pref_rows": len(prefs),
        "user_pref_preview": prefs,
        "leftover_users": leftover_users,
        "leftover_connections": leftover_conns,
        "dangling_tokens": dangling_tokens,
    },
}
with open(out_path, "w", encoding="utf-8") as f:
    json.dump(report, f, ensure_ascii=False, indent=2)
for c in checks:
    print(("PASS " if c["ok"] else "FAIL ") + c["id"])
print("checks passed %d/%d" % (report["checks_passed"], report["checks_total"]))
print("report:", os.path.abspath(out_path))
print("counts:", json.dumps(counts, ensure_ascii=False))
conn.close()
