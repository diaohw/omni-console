#!/usr/bin/env python3
"""Read-only analysis of an OmniConsole cluster SQLite snapshot (security acceptance).

Usage: python analyze_snapshot.py <snapshot.db> [out.json]

Only opens the snapshot in read-only mode; never touches the live 18002 database.
Checks: password hashing at rest, secret encryption at rest, audit persistence,
security-token/session residue. Exit code 0 even if checks fail; findings go to JSON.
"""
import base64
import json
import os
import re
import sqlite3
import sys

TAG = "qmy1e6814"
SECRET_MARKERS = [
    "QaSecEncOnly-" + TAG + "!A9",
    "QaSecOAuthTok-" + TAG + "!Z7",
    "QaSecSshPass-" + TAG + "!S5",
    "QaSec#U-" + TAG + "A1",
    "QaSec#U2-" + TAG + "B2",
    "QaSec#U3-" + TAG + "C3",
    "QaSecWrong#" + TAG,
]
WEAK_PASSWORD = "123456"

snap = sys.argv[1] if len(sys.argv) > 1 else "docs/qa/acceptance-2026-12-24/security/raw/omni-cluster-snapshot.db"
out_path = sys.argv[2] if len(sys.argv) > 2 else os.path.join(os.path.dirname(snap), "snapshot-analysis.json")

uri = "file:" + os.path.abspath(snap).replace("\\", "/") + "?mode=ro"
conn = sqlite3.connect(uri, uri=True)
conn.row_factory = sqlite3.Row


def rows(sql, args=()):
    return [dict(r) for r in conn.execute(sql, args).fetchall()]


def table_names():
    return [r[0] for r in conn.execute("select name from sqlite_master where type='table' order by 1")]


tables = table_names()
counts = {}
for t in tables:
    counts[t] = conn.execute("select count(*) from " + t).fetchone()[0]

raw = open(snap, "rb").read()
marker_hits = {m: raw.count(m.encode("utf-8")) for m in SECRET_MARKERS}

users = rows("select id, username, password_hash, role, created_at from user order by id")
conns = rows("select * from connection order by created_at, id")
db_conns = rows("select * from db_connection order by connection_id")
db_by_id = {d["connection_id"]: d for d in db_conns}
audits = rows("select id, time, user, action, detail from audit order by id")
sessions = rows("select token, username, created_at, expires_at, last_seen from session")
tokens = rows("select kind, token, conn_id, action, fingerprint, risk, reason, expires_at from safety_token")
prefs = rows("select user_id, key, value, updated_at from user_pref")
integrity = conn.execute("pragma integrity_check").fetchone()[0]

# --- users -------------------------------------------------------------
user_summary = [
    {
        "id": u["id"],
        "username": u["username"],
        "role": u["role"],
        "created_at": u["created_at"],
        "password_hash_prefix": (u["password_hash"] or "")[:7],
        "password_hash_len": len(u["password_hash"] or ""),
        "bcrypt": bool(re.match(r"^\$2[aby]\$\d\d\$", u["password_hash"] or "")),
    }
    for u in users
]
usernames = [u["username"] for u in users]
all_bcrypt = all(bool(re.match(r"^\$2[aby]\$\d\d\$", u["password_hash"] or "")) for u in users)
plaintext_hash_hits = [u["username"] for u in users if (u["password_hash"] or "") in ("123456", WEAK_PASSWORD)]
weak_hash = next((u["password_hash"] for u in users if u["username"] == "qasec_w_" + TAG), None)
# bcrypt of '123456' is expensive; verify one weak-password user with a direct bcrypt check if available.
weak_bcrypt_ok = None
try:
    import bcrypt  # type: ignore

    if weak_hash:
        weak_bcrypt_ok = bcrypt.checkpw(WEAK_PASSWORD.encode(), weak_hash.encode())
except Exception:
    weak_bcrypt_ok = None

# --- connections -------------------------------------------------------
def extra_summary(extra_json):
    try:
        e = json.loads(extra_json or "{}")
        if isinstance(e, dict):
            return {
                k: (v[:16] + "..." if isinstance(v, str) and len(v) > 16 else v)
                for k, v in e.items()
            }
        return {"type": type(e).__name__}
    except Exception as exc:  # noqa: BLE001
        return {"parse_error": str(exc)}


conn_summary = []
for c in conns:
    extra_raw = c.get("extra_json") or ""
    extra = {}
    try:
        parsed = json.loads(extra_raw or "{}")
        if isinstance(parsed, dict):
            extra = parsed
    except Exception:
        parsed = {}
    # DB connections keep host/port/user/password_enc in db_connection (1:1), not in connection.
    db = db_by_id.get(c["id"]) or {}
    pw = db.get("password_enc") or c.get("password_enc") or ""
    sshv = c.get("ssh_pass") or ""
    oauth = extra.get("oauthToken") if isinstance(extra, dict) else None

    def cipher_b64(v, prefix=""):
        """AES-GCM output from conn.EncryptPassword: base64(nonce||ciphertext), >=28 bytes."""
        if not isinstance(v, str) or not v:
            return False
        if prefix:
            if not v.startswith(prefix):
                return False
            v = v[len(prefix):]
        try:
            raw = base64.b64decode(v, validate=True)
        except Exception:
            return False
        return len(raw) >= 28

    enc_fields = {
        "password_enc_len": len(pw),
        "password_enc_prefix": pw[:12],
        "password_enc_base64": cipher_b64(pw),
        "password_source": "db_connection" if db.get("password_enc") else ("connection" if c.get("password_enc") else ""),
        "ssh_pass_len": len(sshv),
        "ssh_pass_prefix": sshv[:12],
        "ssh_pass_base64": cipher_b64(sshv),
    }
    sens_extra = {}
    for k in ("oauthToken", "oauthClientSecret", "schemaRegistryPass"):
        if k in extra:
            v = extra.get(k)
            sens_extra[k] = {
                "len": len(v) if isinstance(v, str) else None,
                "prefix": v[:12] if isinstance(v, str) else None,
                "encrypted_marker": isinstance(v, str) and v.startswith("enc:v1:") and cipher_b64(v, "enc:v1:"),
            }
    conn_summary.append(
        {
            "id": c["id"],
            "name": c["name"],
            "type": c["type"],
            "host": db.get("host") or c["host"],
            "port": db.get("port") or c["port"],
            "user": db.get("user") or c["user"],
            "database": db.get("database") or c["database"],
            "read_only": c["read_only"],
            "db_read_only": db.get("read_only"),
            "password_enc": enc_fields,
            "ssh_pass": None,
            "sensitive_extra": sens_extra,
            "extra_keys": sorted(extra.keys()) if isinstance(extra, dict) else [],
            "extra_preview": extra_summary(extra_raw),
        }
    )

conn_plain_markers = []
for c in conns:
    db = db_by_id.get(c["id"]) or {}
    vals = list(c.values()) + list(db.values())
    blob = " ".join(str(v) for v in vals if isinstance(v, (str, int, float)))
    for m in SECRET_MARKERS:
        if m in blob:
            conn_plain_markers.append({"conn": c["name"], "marker": m})

# --- audit -------------------------------------------------------------
from collections import Counter

action_counts = dict(Counter(a["action"] for a in audits))
audit_users = sorted(set(a["user"] or "" for a in audits))
spoof_user = "qasec-spoof-" + TAG
spoof_audits = [a for a in audits if a["user"] == spoof_user]
ddl_audit_users = sorted(set(a["user"] or "" for a in audits if a["action"] == "ddl"))
audit_secret_hits = []
for a in audits:
    joined = (a["detail"] or "") + " " + (a["user"] or "")
    for m in SECRET_MARKERS:
        if m in joined:
            audit_secret_hits.append({"id": a["id"], "marker": m})

# --- sessions / safety tokens -----------------------------------------
session_users = dict(Counter(s["username"] for s in sessions))
session_tokens_redacted = [
    {
        "username": s["username"],
        "token_len": len(s["token"] or ""),
        "expires_at": s["expires_at"],
        "created_at": s["created_at"],
    }
    for s in sessions
]
token_kinds = dict(Counter(t["kind"] for t in tokens))
token_rows = [
    {
        "kind": t["kind"],
        "conn_id": t["conn_id"],
        "action": t["action"],
        "risk": t["risk"],
        "expires_at": t["expires_at"],
        "has_fingerprint": bool(t["fingerprint"]),
    }
    for t in tokens
]


def mk(check_id, ok, detail):
    return {"id": check_id, "ok": bool(ok), "detail": detail}


checks = []

# SNAP-01: bcrypt hash at rest
checks.append(
    mk(
        "SNAP-USER-01",
        all_bcrypt and "qaadmin" in usernames and ("qasec_w_" + TAG) in usernames and ("qasec_badrole_" + TAG) in usernames
        and ("qasec_u_" + TAG) not in usernames,
        {
            "all_bcrypt": all_bcrypt,
            "users": [{"username": u["username"], "role": u["role"], "hash_prefix": u["password_hash_prefix"]} for u in user_summary],
            "note": "W(weak pw 123456) 和 badrole(role 请求 superadmin，实际 role=user) 存在；U 已删除",
            "weak_password_bcrypt_verified": weak_bcrypt_ok,
        },
    )
)
checks.append(
    mk(
        "SNAP-USER-02",
        not plaintext_hash_hits and weak_bcrypt_ok is not False,
        {
            "plaintext_hash_rows": plaintext_hash_hits,
            "weak_password_bcrypt_verified": weak_bcrypt_ok,
            "note": "password_hash 列不是明文；W 的 123456 以 bcrypt 保存（弱口令缺陷在于策略允许创建，不在于明文存储）",
        },
    )
)

# SNAP-03: encrypted secrets at rest, no plaintext markers in file bytes
all_conn_enc = True
enc_detail = []
for c in conns:
    d = db_by_id.get(c["id"]) or {}
    pe = d.get("password_enc") or c.get("password_enc") or ""
    sp = c.get("ssh_pass") or ""
    ex = {}
    try:
        ex = json.loads(c.get("extra_json") or "{}") or {}
    except Exception:
        ex = {}
    def is_cipher(v):
        try:
            return len(base64.b64decode(v, validate=True)) >= 28
        except Exception:
            return False
    ot = ex.get("oauthToken", "") if isinstance(ex, dict) else ""
    ok = (
        bool(pe) and is_cipher(pe)
        and (sp == "" or is_cipher(sp))
        and (("oauthToken" not in ex) or (str(ot).startswith("enc:v1:") and is_cipher(str(ot)[len("enc:v1:"):])))
    )
    all_conn_enc = all_conn_enc and ok
    enc_detail.append(
        {
            "name": c["name"],
            "password_enc_prefix": pe[:12],
            "password_enc_len": len(pe),
            "password_enc_is_base64_cipher": bool(pe) and is_cipher(pe),
            "password_source": "db_connection" if d.get("password_enc") else "connection",
            "ssh_pass_prefix": sp[:12],
            "ssh_pass_len": len(sp),
            "oauthToken_prefix": str(ex.get("oauthToken", ""))[:12] if "oauthToken" in ex else "",
            "enc_ok": ok,
        }
    )
checks.append(
    mk(
        "SNAP-CONN-01",
        all_conn_enc and len(conns) >= 1 and not conn_plain_markers and sum(marker_hits.values()) == 0,
        {
            "connection_count": len(conns),
            "per_connection": enc_detail,
            "plaintext_markers_found_in_conn_rows": conn_plain_markers,
            "plaintext_marker_hits_in_whole_db_file": marker_hits,
            "note": "db_connection.password_enc 与 ssh_pass 为 base64(AES-GCM nonce||ciphertext)（无 enc: 前缀，见 conn/crypto.go:21-40），extra.oauthToken 为 enc:v1:<base64>（见 conn/service.go:496-517）；整库字节中不出现测试密钥明文",
        },
    )
)

# SNAP-04: audit persisted (spoof identity + DDL identity)
checks.append(
    mk(
        "SNAP-AUDIT-01",
        len(audits) > 0 and len(spoof_audits) >= 1 and len(ddl_audit_users) >= 1,
        {
            "audit_count": len(audits),
            "action_counts": action_counts,
            "audit_users": audit_users,
            "spoof_audits": [{"id": a["id"], "user": a["user"], "action": a["action"], "detail": (a["detail"] or "")[:200]} for a in spoof_audits],
            "ddl_audit_users": ddl_audit_users,
            "audit_secret_hits": audit_secret_hits,
        },
    )
)

checks.append(
    mk(
        "SNAP-INTEGRITY-01",
        integrity == "ok",
        {"integrity_check": integrity, "table_counts": counts},
    )
)

report = {
    "snapshot": os.path.abspath(snap),
    "snapshot_bytes": len(raw),
    "tag": TAG,
    "generated_at": __import__("datetime").datetime.now(__import__("datetime").timezone.utc).isoformat(),
    "checks": checks,
    "checks_passed": sum(1 for c in checks if c["ok"]),
    "checks_total": len(checks),
    "observed": {
        "table_counts": counts,
        "users": user_summary,
        "connections": conn_summary,
        "audit_action_counts": action_counts,
        "audit_users": audit_users,
        "audit_count": len(audits),
        "spoof_audit_count": len(spoof_audits),
        "ddl_audit_users": ddl_audit_users,
        "session_users": session_users,
        "session_tokens_redacted": session_tokens_redacted,
        "safety_token_kinds": token_kinds,
        "safety_tokens": token_rows,
        "user_pref_rows": len(prefs),
        "user_pref_preview": [
            {"user_id": p["user_id"], "key": p["key"], "value_len": len(p["value"] or "")} for p in prefs
        ],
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
