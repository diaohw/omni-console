"""Shared helpers for OmniConsole functional API acceptance.

Black-box HTTP harness. No imports from the engine: only HTTP calls to the
running standalone servers. All request/response evidence is written to
docs/qa/acceptance-2026-12-24/functional/evidence/calls.jsonl with secrets masked.
"""
from __future__ import annotations

import datetime as _dt
import json
import re
import sys
import time
from pathlib import Path

import requests

HERE = Path(__file__).resolve()
_OUT_REL = Path("docs") / "qa" / "acceptance-2026-12-24" / "functional"
# Works both from scripts/qa/acceptance/functional and from the delivered
# copy under docs/qa/acceptance-2026-12-24/functional/scripts.
ROOT = next((p for p in (HERE.parent, *HERE.parents) if (p / _OUT_REL).is_dir()), HERE.parents[4])
OUT = ROOT / _OUT_REL
EVID = OUT / "evidence"
RAW = EVID / "raw"

BASE = "http://127.0.0.1:18000"   # standalone: existing production-like data, READ ONLY
FRESH = "http://localhost:18001"   # fresh standalone SQLite, writable

# Existing connections on 18000 (full ids; verified against GET /api/connections)
IDS = {
    "mysql": "25b1a3371df6b96c40b29afffdd89c4b",
    "postgres": "bc4515bed4bf6c3993a1b987ba39f403",
    "redis": "2b038258fdfc956be0068eed4b00906a",
    "dm": "1796802307573",
    "mongodb": "389226006021406720",
    "es": "389226006189178880",
    "kafka": "1796976658047",
    "ssh": "391234739236765696",
    "ssh_unreachable": "1796953259705",
    "rabbitmq": "1797477018343",
    "rocketmq": "391811084618563584",
    "mqtt": "391825577864069120",
    "clickhouse": "393343229795237888",
    "influxdb": "394401873622204416",
    "zookeeper": "394401873756422144",
}

SENSITIVE_KEY = re.compile(r"(?i)^(password|passwd|token|secret|authorization|ssh_?pass|api_?key|x-omni-confirm)$")
SECRET_TEXT = re.compile(r"(?i)(\"(?:password|passwd|token|secret|ssh_?pass)\"\s*:\s*)\"[^\"]*\"")
QUERY_SECRET = re.compile(r"(?i)((?:token|password|secret)=)[^&\s\"]+")


def mask(value, depth=0):
    """Recursively mask secret-looking fields before writing evidence."""
    if depth > 8:
        return "…"
    if isinstance(value, dict):
        out = {}
        for k, v in value.items():
            if SENSITIVE_KEY.match(str(k)) and isinstance(v, (str, int, float)):
                out[k] = "***"
            else:
                out[k] = mask(v, depth + 1)
        return out
    if isinstance(value, list):
        return [mask(v, depth + 1) for v in value]
    if isinstance(value, str):
        return SECRET_TEXT.sub(r'\1"***"', QUERY_SECRET.sub(r"\1***", value))
    return value


def jtext(value, limit=800):
    try:
        if isinstance(value, (dict, list)):
            s = json.dumps(mask(value), ensure_ascii=False, separators=(",", ":"))
        else:
            s = str(value)
    except Exception:
        s = repr(value)
    s = s.replace("\n", " ").replace("\r", " ")
    return s[:limit] + ("…" if len(s) > limit else "")


class Resp:
    def __init__(self, seq, method, url, status_code, text, headers, ms):
        self.seq = seq
        self.method = method
        self.url = url
        self.status_code = status_code
        self.text = text
        self.headers = headers or {}
        self.ms = ms

    def json(self):
        try:
            return json.loads(self.text) if self.text else None
        except Exception:
            return None

    def show(self, limit=350):
        return f"HTTP {self.status_code}: {jtext(self.text, limit)}"


class QA:
    def __init__(self, prefix: str, out_dir: Path | None = None):
        self.prefix = prefix
        self.out = Path(out_dir) if out_dir else OUT
        self.evid = self.out / "evidence"
        self.rawdir = self.evid / "raw"
        self.rawdir.mkdir(parents=True, exist_ok=True)
        self.session = requests.Session()
        self.seq = 0
        self.calls = []
        self.cases = []
        self.defects = []
        self.leftovers = []
        self.t0 = time.time()
        self.calls_file = open(self.evid / "calls.jsonl", "w", encoding="utf-8")
        self.start = _dt.datetime.now().strftime("%Y-%m-%d %H:%M:%S")

    # ---------- HTTP ----------
    def call(self, method, path, body=None, *, base=None, headers=None, timeout=30,
             sensitive=False, stream=False, note=None):
        self.seq += 1
        seq = self.seq
        url = path if str(path).startswith("http") else (base or BASE) + path
        hdrs = {"Accept": "application/json"}
        if headers:
            hdrs.update(headers)
        kwargs = {"headers": hdrs, "timeout": timeout, "stream": stream}
        if body is not None:
            if isinstance(body, (dict, list)):
                kwargs["json"] = body
            else:
                kwargs["data"] = body.encode("utf-8") if isinstance(body, str) else body
                hdrs.setdefault("Content-Type", "application/json")
        t = time.time()
        err = None
        r = None
        try:
            r = self.session.request(method, url, **kwargs)
            text = r.text if not stream else ""  # streamed body is read by caller
            status = r.status_code
        except Exception as e:  # network timeout / reset
            err = f"{type(e).__name__}: {e}"
            text = ""
            status = 0
        ms = int((time.time() - t) * 1000)
        rec = {
            "seq": seq, "ts": _dt.datetime.now().isoformat(timespec="seconds"),
            "method": method, "url": url, "status": status, "ms": ms,
            "note": note,
        }
        if body is not None:
            rec["req"] = jtext(body, 700) if not sensitive else "***"
        if headers:
            rec["req_headers"] = jtext(mask(headers), 300)
        rec["resp"] = "***" if sensitive else jtext(text, 1200)
        if err:
            rec["error"] = err
        self.calls.append(rec)
        self.calls_file.write(json.dumps(rec, ensure_ascii=False) + "\n")
        self.calls_file.flush()
        return Resp(seq, method, url, status, text, dict(r.headers) if r is not None else {}, ms)

    def raw(self, name, data):
        """Persist a (masked) raw response body for a case."""
        p = self.rawdir / f"{name}.json"
        p.write_text(json.dumps(mask(data), ensure_ascii=False, indent=1), encoding="utf-8")
        return str(p.relative_to(ROOT)).replace("\\", "/")

    # ---------- cases ----------
    def record(self, cid, group, title, ok, expected, actual, refs=None, severity=None):
        case = {
            "id": cid, "group": group, "title": title,
            "status": "passed" if ok else "failed",
            "expected": expected, "actual": actual, "refs": refs or [],
            "severity": severity, "time": _dt.datetime.now().isoformat(timespec="seconds"),
        }
        self.cases.append(case)
        return case

    def check(self, cid, group, title, ok, expected, actual, refs=None):
        return self.record(cid, group, title, bool(ok), expected, actual, refs)

    def skip(self, cid, group, title, reason):
        self.cases.append({
            "id": cid, "group": group, "title": title, "status": "skipped",
            "expected": "", "actual": reason, "refs": [],
            "time": _dt.datetime.now().isoformat(timespec="seconds"),
        })

    def defect(self, did, severity, title, detail, evidence="", cids=None):
        self.defects.append({
            "id": did, "severity": severity, "title": title, "detail": detail,
            "evidence": evidence, "cases": cids or [],
        })

    def leftover(self, kind, ident):
        self.leftovers.append({"kind": kind, "id": ident})

    # ---------- confirm helper ----------
    def confirm_write(self, method, path, body=None, *, conn_id=None, base=None,
                      timeout=30, note=None):
        """Execute a data-plane write: handle 428 challenge → confirm → one retry.

        Returns (final_resp, first_resp, confirm_resp).
        """
        base = base or BASE
        r1 = self.call(method, path, body, base=base, timeout=timeout, note=note)
        if r1.status_code != 428:
            return r1, r1, None
        j = r1.json() or {}
        ch = j.get("challengeId")
        if not ch:
            return r1, r1, None
        cid = conn_id or (path.rstrip("/").split("/")[3] if path.startswith("/api/") else "")
        c = self.call("POST", f"/api/database/{cid}/safety/confirm",
                      {"challengeId": ch}, base=base, sensitive=True,
                      note="confirm challenge (token not logged)")
        token = (c.json() or {}).get("token", "")
        r2 = self.call(method, path, body, base=base, timeout=timeout,
                       headers={"X-Omni-Confirm": token},
                       note="retry with one-time confirm token")
        return r2, r1, c

    def save(self):
        self.calls_file.close()
        summary = {
            "started": self.start, "finished": _dt.datetime.now().strftime("%Y-%m-%d %H:%M:%S"),
            "prefix": self.prefix, "base": BASE, "fresh": FRESH,
            "calls": len(self.calls), "cases": len(self.cases),
            "passed": sum(1 for c in self.cases if c["status"] == "passed"),
            "failed": sum(1 for c in self.cases if c["status"] == "failed"),
            "skipped": sum(1 for c in self.cases if c["status"] == "skipped"),
            "defects": self.defects, "leftovers": self.leftovers,
        }
        (self.evid / "cases.json").write_text(
            json.dumps(self.cases, ensure_ascii=False, indent=1), encoding="utf-8")
        (self.evid / "summary.json").write_text(
            json.dumps(summary, ensure_ascii=False, indent=1), encoding="utf-8")
        return summary
