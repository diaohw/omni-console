# -*- coding: utf-8 -*-
"""检查某表的表级/列级 collation 采集结果。"""
import json
import sys
import urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
BASE = "http://127.0.0.1:18000"


def main():
    schema = sys.argv[1] if len(sys.argv) > 1 else "gogs"
    table = sys.argv[2] if len(sys.argv) > 2 else "access_token"
    conns = json.load(urllib.request.urlopen(BASE + "/api/connections", timeout=30))
    conn = next(c for c in conns if c["type"] == "mysql")

    ts = json.load(urllib.request.urlopen(f"{BASE}/api/database/{conn['id']}/tables?schema={schema}", timeout=60))
    t = next((x for x in ts if x["name"] == table), None)
    print("表级:", {k: t.get(k) for k in ("name", "engine", "charset", "collation", "rowFormat")} if t else "未找到")

    cs = json.load(urllib.request.urlopen(f"{BASE}/api/database/{conn['id']}/columns?schema={schema}&table={table}", timeout=60))
    for c in cs[:4]:
        print(f"  列 {c['name']:<20} charset={c.get('charset')!r:<12} collation={c.get('collation')!r}")


if __name__ == "__main__":
    main()
