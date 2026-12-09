# -*- coding: utf-8 -*-
"""探测单个表的重建接口，打印错误详情。"""
import json
import sys
import urllib.error
import urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
BASE = "http://127.0.0.1:18000"


def main():
    db_type = sys.argv[1] if len(sys.argv) > 1 else "mysql"
    schema = sys.argv[2] if len(sys.argv) > 2 else "yx-scenario"
    table = sys.argv[3] if len(sys.argv) > 3 else "data_param"

    conns = json.load(urllib.request.urlopen(BASE + "/api/connections", timeout=30))
    conn = next(c for c in conns if c["type"] == db_type)
    url = f"{BASE}/api/database/{conn['id']}/table/ddl/rebuild?schema={schema}&table={table}"
    try:
        with urllib.request.urlopen(url, timeout=90) as r:
            data = json.loads(r.read().decode("utf-8"))
        print("OK")
        print("--- originalErr:", data.get("originalErr"))
        print("--- rebuilt ---")
        print(data["rebuilt"])
    except urllib.error.HTTPError as e:
        print("HTTP", e.code)
        print(e.read().decode("utf-8", "replace")[:800])


if __name__ == "__main__":
    main()
