"""Final post-cleanup sanity check (read-only)."""
import json
import requests

c = requests.get("http://127.0.0.1:18000/api/connections", timeout=30).json()
print("18000 connections:", len(c), "qa/perf leftovers:", [x["name"] for x in c if "qa" in x["name"].lower() or "perf" in x["name"].lower()])
sql = "SELECT datname FROM pg_database WHERE datname LIKE 'omni_perf_qa_%'"
r = requests.post("http://127.0.0.1:18000/api/database/bc4515bed4bf6c3993a1b987ba39f403/query",
                  json={"sql": sql, "limit": 10}, timeout=60)
print("18000 qa dbs:", r.status_code, r.text[:200])
print("18001 connections:", requests.get("http://localhost:18001/api/connections", timeout=30).json())
print("health:", requests.get("http://127.0.0.1:18000/healthz").status_code,
      requests.get("http://localhost:18001/healthz").status_code)
