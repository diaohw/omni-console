"""Read-only recon of OmniConsole acceptance instances (18000/18001).

Prints endpoint status, payload shape and connection inventory (without secrets).
"""
import json
import time
import requests

BASES = ["http://127.0.0.1:18000", "http://localhost:18001"]
PATHS = [
    "/healthz", "/api/auth/mode", "/api/auth/me", "/api/connections",
    "/api/connections/health?force=1", "/api/groups", "/api/settings/runtime",
    "/api/settings/engine", "/api/dialects", "/api/preferences",
]


def main():
    for base in BASES:
        print("=" * 30, base)
        for p in PATHS:
            t = time.perf_counter()
            try:
                r = requests.get(base + p, timeout=20)
                dt = (time.perf_counter() - t) * 1000
                print(f"{p} -> {r.status_code} {len(r.content)}B {dt:.1f}ms | {r.text[:220]!r}")
            except Exception as e:  # noqa: BLE001
                print(p, "ERR", repr(e))
        # connection inventory (masked)
        try:
            cs = requests.get(base + "/api/connections", timeout=20).json()
            print(f"connections: {len(cs)}")
            for c in cs:
                keys = ("id", "name", "type", "kind", "driver", "host", "port", "database", "dbName", "readOnly", "group")
                print({k: c.get(k) for k in keys if k in c}, "allkeys=", sorted(c.keys()))
        except Exception as e:  # noqa: BLE001
            print("connections parse err", e)


if __name__ == "__main__":
    main()
