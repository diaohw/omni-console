# -*- coding: utf-8 -*-
"""对比 MySQL/PG 的「原生 DDL」与「采集数据重建 DDL」（规范化后比较）。"""
import json
import re
import sys
import urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")

BASE = "http://127.0.0.1:18000"


def get(path):
    with urllib.request.urlopen(BASE + path, timeout=60) as r:
        return json.loads(r.read().decode("utf-8"))


def norm_line(s: str) -> str:
    """把一行 DDL 归一化为「语义等价」的规范形式。"""
    s = s.strip().rstrip(",;").strip()
    if not s:
        return ""
    s = s.replace("`", "").replace('"', "")
    s = " ".join(s.split())
    # 表名去掉库名前缀
    s = re.sub(r"(?i)create table [a-z0-9_\-]+\.", "CREATE TABLE ", s)
    # NULL DEFAULT NULL -> DEFAULT NULL（MySQL 里 NULL 是默认）
    s = re.sub(r"(?i)\bNULL DEFAULT NULL\b", "DEFAULT NULL", s)
    # 可空列默认就是 NULL，DEFAULT NULL 一律去掉（等价写法）
    s = re.sub(r"(?i)\s+DEFAULT NULL\b", "", s)
    # "NULL DEFAULT x" 与 "DEFAULT x" 等价（仅可空列；NOT NULL 保留）
    s = re.sub(r"(?i)(?<!NOT)\s+NULL\s+DEFAULT\b", " DEFAULT", s)
    # 括号内逗号后空格统一（(A,B) 与 (A, B) 等价）
    s = re.sub(r",\s+", ",", s)
    # 列级 CHARACTER SET / COLLATE 与表默认一致时，MySQL 可能省略；
    # 显式写出语义等价，统一去掉以便对比
    s = re.sub(r"(?i)\s+CHARACTER SET [A-Z0-9_]+", "", s)
    s = re.sub(r"(?i)\s+COLLATE [A-Z0-9_]+", "", s)
    # 默认值 '0' / '1' 与 0 / 1 等价，去掉数值默认值的引号
    s = re.sub(r"(?i)DEFAULT '(-?\d+(?:\.\d+)?)'", r"DEFAULT \1", s)
    # 主键 USING BTREE 是默认，去掉
    s = re.sub(r"(?i)\s+USING BTREE", "", s)
    # 表选项里的 COLLATE=xxx 与 DEFAULT CHARSET 重复，去掉
    s = re.sub(r"(?i)\s+COLLATE=[a-z0-9_]+", "", s)
    # 内联 KEY / UNIQUE KEY 归一为 CREATE INDEX 形式
    m = re.match(r"(?i)^(?:UNIQUE\s+)?KEY\s+([a-z0-9_]+)\s*\((.*?)\)(\s+COMMENT\s+'.*')?$", s)
    if m:
        prefix = "UNIQUE " if s.upper().startswith("UNIQUE") else ""
        cols = ", ".join(c.strip() for c in m.group(2).split(","))
        tail = m.group(3) or ""
        s = f"CREATE {prefix}INDEX {m.group(1)} ({cols}){tail}"
    # 内联 CONSTRAINT ... FOREIGN KEY 与 ALTER TABLE ADD CONSTRAINT ... 归一
    m3 = re.search(r"(?i)CONSTRAINT\s+(\S+)\s+FOREIGN KEY\s*(\(.*)$", s)
    if m3:
        body = m3.group(2)
        body = re.sub(r"(?i)REFERENCES\s+[a-z0-9_\-]+\.", "REFERENCES ", body)
        s = f"FOREIGN KEY {m3.group(1)} {body}"
    # 重建侧的 CREATE INDEX 去掉表名前缀，只保留索引名与列
    m2 = re.match(
        r"(?i)^CREATE\s+(UNIQUE\s+)?INDEX\s+([a-z0-9_]+)\s+ON\s+\S+\s*\((.*?)\)(\s+COMMENT\s+'.*')?$",
        s,
    )
    if m2:
        prefix = "UNIQUE " if m2.group(1) else ""
        cols = ", ".join(c.strip() for c in m2.group(3).split(","))
        tail = m2.group(4) or ""
        s = f"CREATE {prefix}INDEX {m2.group(2)} ({cols}){tail}"
    return s.upper()


def norm_lines(text: str):
    out = set()
    for raw in text.splitlines():
        n = norm_line(raw)
        if not n:
            continue
        # CREATE TABLE xxx ( / ) ENGINE=... 这两行统一
        if n.startswith("CREATE TABLE"):
            n = "CREATE TABLE"
        if n.startswith(")"):
            n = "TABLE OPTIONS"
        out.add(n)
    return out


def compare(db_type: str, schema: str, table: str) -> bool:
    conns = get("/api/connections")
    conn = next(c for c in conns if c["type"] == db_type)
    data = get(
        f"/api/database/{conn['id']}/table/ddl/rebuild?schema={schema}&table={table}"
    )
    a = norm_lines(data["original"])
    b = norm_lines(data["rebuilt"])
    only_a = sorted(a - b)
    only_b = sorted(b - a)
    ok = not only_a and not only_b

    mark = "OK  " if ok else "DIFF"
    print(f"[{mark}] {schema}.{table}  同={len(a & b)} 缺={len(only_a)} 多={len(only_b)}")
    if not ok:
        for x in only_a:
            print(f"        - {x}")
        for x in only_b:
            print(f"        + {x}")
    return ok


def main():
    db_type = sys.argv[1] if len(sys.argv) > 1 else "mysql"
    schema = sys.argv[2] if len(sys.argv) > 2 else "platform_system"
    limit = int(sys.argv[3]) if len(sys.argv) > 3 else 5

    conns = get("/api/connections")
    conn = next(c for c in conns if c["type"] == db_type)
    tables = get(f"/api/database/{conn['id']}/tables?schema={schema}")
    names = [t["name"] for t in tables][:limit]

    print("=" * 70)
    print(f"{db_type} / {schema}  共 {len(tables)} 张表，抽样 {len(names)} 张")
    print("=" * 70)
    ok_cnt = 0
    for n in names:
        try:
            if compare(db_type, schema, n):
                ok_cnt += 1
        except Exception as e:  # noqa: BLE001
            print(f"[ERR ] {schema}.{n}: {e}")
    print("-" * 70)
    print(f"一致 {ok_cnt} / {len(names)}")


if __name__ == "__main__":
    main()
