# -*- coding: utf-8 -*-
"""把某个库的所有表结构（由采集数据重建的 DDL）导出到 schema.sql。"""
import json
import sys
import urllib.parse
import urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
BASE = "http://127.0.0.1:18000"

SKIP = {"information_schema", "mysql", "performance_schema", "sys"}


def get(path):
    return json.load(urllib.request.urlopen(BASE + path, timeout=120))


def main():
    db_type = sys.argv[1] if len(sys.argv) > 1 else "postgresql"
    only_db = sys.argv[2] if len(sys.argv) > 2 else ""
    out = sys.argv[3] if len(sys.argv) > 3 else r"E:\Workspace\omni-console\schema.sql"

    conns = get("/api/connections")
    conn = next(c for c in conns if c["type"] == db_type)
    cid = conn["id"]

    dbs = [only_db] if only_db else [
        d for d in get(f"/api/database/{cid}/databases") if d.lower() not in SKIP
    ]

    lines = [
        "-- ============================================================",
        f"-- Schema dump  ({conn.get('name')} / {db_type})",
        "-- Generated from dialect metadata (结构快照 -> DDL)",
        "-- ============================================================",
        "",
    ]

    total = 0
    for db in dbs:
        try:
            tables = get(f"/api/database/{cid}/tables?schema={urllib.parse.quote(db)}")
        except Exception as e:  # noqa: BLE001
            print(f"  [SKIP] {db}: {e}")
            continue
        if not tables:
            continue

        lines.append("")
        lines.append(f"-- ---------- {db} ({len(tables)} tables) ----------")
        lines.append("")

        for t in tables:
            ts = t.get("schema") or db
            url = f"/api/database/{cid}/table/ddl/rebuild?schema={urllib.parse.quote(ts)}&table={urllib.parse.quote(t['name'])}"
            if db_type == "postgresql":
                url += f"&database={urllib.parse.quote(db)}"
            try:
                data = get(url)
                ddl = (data.get("rebuilt") or "").strip()
                if not ddl:
                    continue
                lines.append(f"-- {db}.{t['name']}")
                lines.append(ddl.rstrip(";") + ";")
                if t.get("comment"):
                    lines.append(f"-- COMMENT: {t['comment']}")
                lines.append("")
                total += 1
            except Exception as e:  # noqa: BLE001
                lines.append(f"-- {db}.{t['name']}  -- ERROR: {e}")
                lines.append("")

    with open(out, "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(lines))

    print(f"已导出 {total} 张表 -> {out}")


if __name__ == "__main__":
    main()
