#!/usr/bin/env python3
"""Post-run cleanup verifier for the OmniConsole functional acceptance suite.

Read-only: checks that the QA prefix from evidence/summary.json left no test
objects in any data source and that the 18000 connection set is unchanged.
Writes only evidence/cleanup_verification.json.

Usage: python scripts/qa/acceptance/functional/verify_cleanup.py [--prefix PFX]
"""
import argparse
import json
import re
import time
from pathlib import Path

import requests

_HERE = Path(__file__).resolve().parent
_FUNCTIONAL = next((p for p in (_HERE, *_HERE.parents)
                    if p.name == "functional" and (p / "evidence").is_dir()), None)
if _FUNCTIONAL is None:  # normal layout: scripts/qa/acceptance/functional -> repo root
    _FUNCTIONAL = Path(__file__).resolve().parents[4] / "docs" / "qa" / "acceptance-2026-12-24" / "functional"
EVID = _FUNCTIONAL / "evidence"
MAIN = "http://127.0.0.1:18000"
FRESH = "http://localhost:18001"

IDS = {
    "mysql": "25b1a3371df6b96c40b29afffdd89c4b",
    "postgres": "bc4515bed4bf6c3993a1b987ba39f403",
    "redis": "2b038258fdfc956be0068eed4b00906a",
    "dm": "1796802307573",
    "mongo": "389226006021406720",
    "es": "389226006189178880",
    "kafka": "1796976658047",
    "ssh": "391234739236765696",
    "rabbit": "1797477018343",
    "rocket": "391811084618563584",
    "mqtt": "391825577864069120",
    "clickhouse": "393343229795237888",
    "influx": "394401873622204416",
    "zk": "394401873756422144",
}
EXPECTED_MAIN = set(IDS.values()) | {"1796953259705"}  # includes the extra SSH connection "17"


def get(path):
    r = requests.get(MAIN + path, timeout=20)
    try:
        return r.status_code, r.json()
    except Exception:
        return r.status_code, r.text


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--prefix", default=None)
    ap.add_argument("--out", default=str(EVID / "cleanup_verification.json"))
    a = ap.parse_args()

    summary = json.loads((EVID / "summary.json").read_text(encoding="utf-8"))
    cases = json.loads((EVID / "cases.json").read_text(encoding="utf-8"))
    calls = [json.loads(x) for x in (EVID / "calls.jsonl").read_text(encoding="utf-8").splitlines() if x.strip()]
    pfx = a.prefix or summary["prefix"]

    checks = []

    def rec(name, ok, actual):
        checks.append({"name": name, "ok": bool(ok), "actual": actual})

    sc, cs = get("/api/connections")
    got = {x.get("id") for x in cs} if isinstance(cs, list) else set()
    rec("main_connections_15_expected_ids", sc == 200 and got == EXPECTED_MAIN,
        {"status": sc, "count": len(got), "missing": sorted(EXPECTED_MAIN - got), "extra": sorted(got - EXPECTED_MAIN)})
    sc, gs = get("/api/groups")
    rec("main_groups_2", sc == 200 and isinstance(gs, list) and len(gs) >= 2,
        {"status": sc, "names": [x.get("name") for x in gs] if isinstance(gs, list) else gs})

    # 18001 is a shared fresh instance: compare with the baseline observed at this run's start.
    mg20 = next((c for c in cases if c["id"] == "MGMT-20"), None)
    base = None
    if mg20:
        m = re.search(r"start=\[([^\]]*)\]", mg20.get("actual", ""))
        if m:
            base = sorted(re.findall(r"\d+", m.group(1)))
    sr = requests.get(FRESH + "/api/connections", timeout=20)
    cur = sr.json() if sr.status_code == 200 else []
    cur_ids = sorted(str(x.get("id")) for x in cur)
    rec("fresh_18001_ids_match_run_baseline", base is not None and cur_ids == base,
        {"status": sr.status_code, "baseline": base, "current": cur_ids})

    # Any connection created through POST /api/connections in this run must be gone.
    created = []
    for c in calls:
        if c.get("method") == "POST" and c.get("url", "").split("?")[0].endswith("/api/connections") and c.get("status") == 200:
            try:
                cid = json.loads(c["resp"]).get("id")
            except Exception:
                cid = None
            if cid:
                created.append(cid)
    present_created = sorted(set(created) & set(cur_ids))
    rec("fresh_created_ids_absent", not present_created and f"{pfx}_ghost" not in cur_ids,
        {"created_ids": created, "still_present": present_created, "ghost_present": f"{pfx}_ghost" in cur_ids})

    st, keys = get(f"/api/redis/{IDS['redis']}/keys?pattern={pfx}*")
    rec("redis_prefix_keys_empty", st == 200 and keys == [], {"status": st, "keys": keys})

    mr = requests.post(MAIN + f"/api/mongo/{IDS['mongo']}/find", timeout=20,
                       json={"database": "omni_test", "collection": "users", "filter": json.dumps({"qa": pfx}), "limit": 2})
    try:
        mj = mr.json()
    except Exception:
        mj = mr.text
    rec("mongo_qa_docs_empty", mr.status_code == 200 and mj == [], {"status": mr.status_code, "result": mj})

    st, es = get(f"/api/es/{IDS['es']}/indices")
    es_qa = [x for x in es if isinstance(x, str) and ("qa_api" in x or "qa-" in x)] if isinstance(es, list) else []
    rec("es_qa_indices_empty", st == 200 and not es_qa, {"status": st, "indices": es, "qa_matches": es_qa})

    st, influx = get(f"/api/influxdb/{IDS['influx']}/measurements?bucket=omni_demo")
    influx_qa = [x for x in influx if isinstance(x, str) and pfx in x] if isinstance(influx, list) else []
    rec("influx_qa_measurement_absent", st == 200 and not influx_qa, {"status": st, "measurements": influx, "qa_matches": influx_qa})

    st, kt = get(f"/api/kafka/{IDS['kafka']}/topics")
    kt_qa = [x.get("name") for x in kt if isinstance(x, dict) and "qa_api" in (x.get("name") or "")] if isinstance(kt, list) else []
    rec("kafka_qa_topic_absent", st == 200 and not kt_qa, {"status": st, "topics": kt, "qa_matches": kt_qa})

    st, rq = get(f"/api/rabbitmq/{IDS['rabbit']}/queues?vhost=%2F")
    rq_qa = [x.get("name") for x in rq if isinstance(x, dict) and "qa_api" in (x.get("name") or "")] if isinstance(rq, list) else []
    rec("rabbit_qa_queue_absent", st == 200 and not rq_qa, {"status": st, "qa_matches": rq_qa, "queue_count": len(rq) if isinstance(rq, list) else None})

    st, rt = get(f"/api/rocketmq/{IDS['rocket']}/topics")
    rt_qa = [x.get("name") for x in rt if isinstance(x, dict) and "qa_api" in (x.get("name") or "")] if isinstance(rt, list) else []
    rec("rocket_qa_topic_absent", st == 200 and not rt_qa, {"status": st, "topics": rt, "qa_matches": rt_qa})

    st, zk = get(f"/api/zk/{IDS['zk']}/children?path=%2F")
    zk_qa = [x for x in zk if isinstance(x, str) and "qa_api" in x] if isinstance(zk, list) else []
    rec("zk_qa_znode_absent", st == 200 and not zk_qa, {"status": st, "children": zk, "qa_matches": zk_qa})

    ssh = requests.get(MAIN + f"/api/ssh/{IDS['ssh']}/file?path=%2Ftmp%2F{pfx}_ssh.txt", timeout=20)
    rec("ssh_temp_file_absent", ssh.status_code != 200, {"status": ssh.status_code, "body": ssh.text[:160]})

    st, rt_settings = get("/api/settings/runtime")
    rec("runtime_idle_timeout_15", st == 200 and rt_settings.get("idleTimeoutMinutes") == 15,
        {"status": st, "idleTimeoutMinutes": rt_settings.get("idleTimeoutMinutes") if isinstance(rt_settings, dict) else None})

    all_ok = all(c["ok"] for c in checks)
    out = {"prefix": pfx, "checkedAt": time.strftime("%Y-%m-%d %H:%M:%S"), "allClean": all_ok, "checks": checks}
    Path(a.out).write_text(json.dumps(out, ensure_ascii=False, indent=1), encoding="utf-8")
    print(json.dumps(out, ensure_ascii=False, indent=1))
    print("ALL CLEAN" if all_ok else "LEFTOVER/UNEXPECTED STATE FOUND")
    return 0 if all_ok else 1


if __name__ == "__main__":
    raise SystemExit(main())
