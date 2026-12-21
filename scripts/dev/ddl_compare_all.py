# -*- coding: utf-8 -*-
"""遍历所有业务库，逐表对比原生 DDL 与采集重建 DDL。"""
import os
import sys
import urllib.request

# ddl_compare 与本文件同目录，直接按脚本位置加入 sys.path，避免写死仓库绝对路径
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from ddl_compare import get, norm_lines  # noqa: E402

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
urllib.request  # 保持导入

SKIP = {"information_schema", "mysql", "performance_schema", "sys"}


def main():
    db_type = sys.argv[1] if len(sys.argv) > 1 else "mysql"
    conns = get("/api/connections")
    conn = next(c for c in conns if c["type"] == db_type)
    cid = conn["id"]

    dbs = get(f"/api/database/{cid}/databases")
    total = ok_cnt = diff_cnt = err_cnt = 0
    failures = []

    for db in dbs:
        if db.lower() in SKIP:
            continue
        try:
            tables = get(f"/api/database/{cid}/tables?schema={db}")
        except Exception as e:  # noqa: BLE001
            print(f"[ERR ] {db}: {e}")
            continue
        for t in tables:
            name = t["name"]
            # PG 的 schema 是表的真实 schema（public），MySQL 等于库名
            tbl_schema = t.get("schema") or db
            total += 1
            try:
                url = (
                    f"/api/database/{cid}/table/ddl/rebuild"
                    f"?schema={tbl_schema}&table={name}"
                )
                if db_type == "postgresql":
                    url += f"&database={db}"
                data = get(url)
                a = norm_lines(data["original"])
                b = norm_lines(data["rebuilt"])
                if a == b:
                    ok_cnt += 1
                else:
                    diff_cnt += 1
                    failures.append((db, name, sorted(a - b), sorted(b - a)))
            except Exception as e:  # noqa: BLE001
                err_cnt += 1
                failures.append((db, name, [f"ERROR {e}"], []))

    print("=" * 70)
    print(f"{db_type} 全库对比：共 {total} 张表")
    print(f"  一致 {ok_cnt}   差异 {diff_cnt}   失败 {err_cnt}")
    print("=" * 70)
    for db, name, only_a, only_b in failures[:15]:
        print(f"[DIFF] {db}.{name}")
        for x in only_a[:4]:
            print(f"        - {x}")
        for x in only_b[:4]:
            print(f"        + {x}")
    if len(failures) > 15:
        print(f"... 另有 {len(failures) - 15} 张表存在差异")


if __name__ == "__main__":
    main()
