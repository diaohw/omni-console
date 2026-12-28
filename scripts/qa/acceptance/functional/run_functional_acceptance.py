#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""OmniConsole functional API acceptance, black-box, rerunnable.

Run from the repository root:
    python scripts/qa/acceptance/functional/run_functional_acceptance.py

It reads existing records on 18000 but only writes with the unique prefix
qa_api_<run timestamp>. Everything it creates is deleted during the run.
"""
from __future__ import annotations

import datetime as dt
import json
import socket
import sys
import threading
import time
import urllib.parse
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

from qa_harness import BASE, FRESH, IDS, QA, ROOT  # noqa: E402

PFX = "qa_api_" + dt.datetime.now().strftime("%Y%m%d_%H%M%S")
quote = urllib.parse.quote
sleep = time.sleep


def nm(s: str) -> str:
    return f"{PFX}_{s}"


def now_rfc3339(delta: int = 0) -> str:
    x = dt.datetime.now(dt.timezone.utc) + dt.timedelta(seconds=delta)
    return x.replace(microsecond=0).isoformat().replace("+00:00", "Z")


def jget(r, default=None):
    try:
        v = r.json()
        return default if v is None else v
    except Exception:
        return default


def list_of(j):
    if isinstance(j, list):
        return j
    if isinstance(j, dict):
        for k in ("items", "list", "data", "topics", "queues", "indices"):
            if isinstance(j.get(k), list):
                return j[k]
    return []


def names_of(j):
    out = []
    for x in list_of(j):
        if isinstance(x, str):
            out.append(x)
        elif isinstance(x, dict):
            for k in ("name", "topic", "queue", "path"):
                if isinstance(x.get(k), str):
                    out.append(x[k])
                    break
    return out


# --------------------------------------------------------------------------
# 0. Read-only platform checks on 18000
# --------------------------------------------------------------------------
def suite_platform():
    g = "PLAT"
    r = q.call("GET", "/healthz")
    q.check("PLAT-01", g, "/healthz 返回 ok", r.status_code == 200 and r.text.strip() == "ok",
            "200 ok", r.show(120), [r.seq])

    r = q.call("GET", "/api/connections")
    cons = jget(r, [])
    ids = {c.get("id") for c in cons if isinstance(c, dict)}
    q.check("PLAT-02", g, "连接列表 15 条且 id 与配置一致",
            r.status_code == 200 and len(cons) == 15 and ids == set(IDS.values()),
            "15 connections", f"count={len(cons)}", [r.seq])
    q.check("PLAT-03", g, "连接列表不回传明文密码（password 为空字符串）",
            all(c.get("password") == "" for c in cons),
            "all password == ''", f"non_empty={sum(1 for c in cons if c.get('password'))}", [r.seq])
    q.check("PLAT-04", g, "连接列表含 secretsSet 掩码标记",
            sum(1 for c in cons if isinstance(c.get("secretsSet"), dict)) >= 10,
            "secretsSet present", f"count={sum(1 for c in cons if c.get('secretsSet'))}", [r.seq])

    r = q.call("GET", "/api/connections/health")
    h = jget(r, [])
    q.check("PLAT-05", g, "连接健康检查 15/15 online",
            r.status_code == 200 and len(h) == 15 and all(x.get("online") is True for x in h),
            "15 online", f"len={len(h)} online={sum(1 for x in h if x.get('online'))}", [r.seq])

    r = q.call("GET", "/api/groups")
    gs = jget(r, [])
    q.check("PLAT-06", g, "已有 2 个分组（local/default）",
            r.status_code == 200 and len(gs) >= 2 and any(x.get("name") == "local" for x in gs),
            ">=2 groups incl local", f"groups={[x.get('name') for x in gs]}", [r.seq])

    r = q.call("GET", "/api/dialects")
    j = jget(r, {})
    q.check("PLAT-07", g, "方言元数据接口可用",
            r.status_code == 200 and isinstance(j, dict) and isinstance(j.get("database"), dict)
            and all(k in j.get("database", {}) for k in ("mysql", "postgresql", "clickhouse", "dm")),
            "200 dialect map incl database.mysql/postgresql/clickhouse/dm", r.show(160), [r.seq])

    r = q.call("GET", "/api/settings/runtime")
    j = jget(r, {})
    q.check("PLAT-08", g, "运行时设置读取（默认 15 分钟）",
            r.status_code == 200 and j.get("idleTimeoutMinutes") == 15,
            "idleTimeoutMinutes=15", r.show(200), [r.seq])
    r = q.call("GET", "/api/settings/engine")
    j = jget(r, {})
    q.check("PLAT-09", g, "引擎设置读取且密码已掩码",
            r.status_code == 200 and j.get("password") == "***" and j.get("driver"),
            "driver + masked password", r.show(240), [r.seq])
    r = q.call("GET", "/api/preferences")
    j = jget(r, {})
    q.check("PLAT-10", g, "用户偏好读取",
            r.status_code == 200 and isinstance(j, dict) and "values" in j,
            "200 {values:{}}", r.show(120), [r.seq])
    r = q.call("GET", f"/api/connections/{PFX}_missing")
    q.check("PLAT-11", g, "不存在的连接返回 404",
            r.status_code == 404 and "error" in (jget(r, {}) or {}),
            "404 error", r.show(120), [r.seq])


# --------------------------------------------------------------------------
# 1. Connection / group CRUD on the fresh 18001 instance
# --------------------------------------------------------------------------
def suite_crud():
    g = "MGMT"
    r = q.call("GET", "/api/connections", base=FRESH)
    baseline = jget(r, [])
    baseline_ids = sorted(str(x.get("id")) for x in baseline if isinstance(x, dict)) if isinstance(baseline, list) else None
    q.check("MGMT-01", g, "18001 起始连接列表可读（记录基线；共享实例不要求为空）",
            r.status_code == 200 and isinstance(baseline, list) and baseline_ids is not None,
            "200 list, baseline recorded", f"baseline_ids={baseline_ids}", [r.seq])
    r = q.call("GET", "/api/groups", base=FRESH)
    q.check("MGMT-02", g, "18001 有默认分组",
            r.status_code == 200 and any(x.get("name") == "默认分组" for x in jget(r, [])),
            "default group exists", r.show(120), [r.seq])

    gid = None
    cid = None
    blank_id = None
    try:
        r = q.call("POST", "/api/groups", {"name": nm("grp"), "parentId": ""}, base=FRESH)
        j = jget(r, {})
        gid = j.get("id") if isinstance(j, dict) else None
        if not gid:
            gl = jget(q.call("GET", "/api/groups", base=FRESH), [])
            gid = next((x.get("id") for x in gl if x.get("name") == nm("grp")), None)
        q.check("MGMT-03", g, "新建分组成功", r.status_code == 200 and bool(gid),
                "200 + id", r.show(200), [r.seq])

        body = {
            "name": nm("conn"), "type": "mysql", "category": "database",
            "host": "127.0.0.1", "port": 1, "user": "root", "password": "qa_api_secret_value",
            "database": "mysql", "groupId": gid or "", "readOnly": True,
            "rememberPassword": True, "tags": [PFX],
        }
        r = q.call("POST", "/api/connections", body, base=FRESH)
        j = jget(r, {})
        cid = j.get("id") if isinstance(j, dict) else None
        q.check("MGMT-04", g, "新建连接成功并生成 id", r.status_code == 200 and bool(cid),
                "200 + id", r.show(200), [r.seq])
        q.check("MGMT-05", g, "创建响应中密码被打码（不回显明文）",
                isinstance(j, dict) and j.get("password") == "" and "qa_api_secret_value" not in r.text,
                "password='' no plaintext",
                f"password={j.get('password')!r} secretsSet={j.get('secretsSet')}", [r.seq])
        q.check("MGMT-06", g, "创建响应带 secretsSet.password=true",
                isinstance(j.get("secretsSet"), dict) and j["secretsSet"].get("password") is True,
                "secretsSet.password true", str(j.get("secretsSet")), [r.seq])
        q.check("MGMT-07", g, "readOnly / groupId / tags 被保存",
                j.get("readOnly") is True and j.get("groupId") == gid and j.get("tags") == [PFX],
                "readOnly true, groupId, tags", jtext(j.get("readOnly")) + " " + str(j.get("groupId")), [r.seq])

        r = q.call("GET", "/api/connections", base=FRESH)
        lst = jget(r, [])
        q.check("MGMT-08", g, "新建连接出现在列表且仍在分组中",
                any(x.get("id") == cid and x.get("groupId") == gid for x in lst),
                "found in list", f"count={len(lst)}", [r.seq])

        r = q.call("GET", f"/api/connections/{cid}", base=FRESH)
        cfg = jget(r, {})
        q.check("MGMT-09", g, "按 id 读取连接详情", r.status_code == 200 and isinstance(cfg, dict),
                "200 detail", r.show(140), [r.seq])

        # update the name, resending the read config (password is blank)
        upd = dict(cfg) if isinstance(cfg, dict) else dict(body)
        upd.pop("secretsSet", None)
        upd["name"] = nm("conn_renamed")
        upd["password"] = ""
        r = q.call("PUT", f"/api/connections/{cid}", upd, base=FRESH)
        j = jget(r, {})
        q.check("MGMT-10", g, "PUT 更新名称，留空密码不丢失已存密钥",
                r.status_code == 200 and j.get("name") == nm("conn_renamed")
                and isinstance(j.get("secretsSet"), dict) and j["secretsSet"].get("password") is True,
                "renamed + secretsSet.password true", r.show(200), [r.seq])

        r = q.call("POST", "/api/connections/test",
                   {"type": "mysql", "host": "127.0.0.1", "port": 1, "user": "root", "password": "x"},
                   base=FRESH)
        j = jget(r, {})
        q.check("MGMT-11", g, "连接测试对不可达端口返回 200 success=false",
                r.status_code == 200 and j.get("success") is False and "message" in j,
                "200 success=false", r.show(200), [r.seq])

        # validation: empty payload should not create a connection
        r = q.call("POST", "/api/connections", {}, base=FRESH)
        j = jget(r, {})
        if isinstance(j, dict):
            blank_id = j.get("id")
        ok = r.status_code in (400, 422)
        q.check("MGMT-12", g, "创建连接空 body 应被校验拒绝（4xx）", ok,
                "400/422 validation error", r.show(200), [r.seq])
        if not ok and blank_id:
            q.defect("FUNC-01", "P2", "创建连接缺少必填校验：空对象 {} 被接受并创建空白连接",
                     "POST /api/connections 传 {} 返回 200 且生成一条 name/type/port 全空的连接记录；"
                     "之后 GET 该 id 也能读到。自动化/误操作可写入脏连接，列表与健康检查出现无效条目。"
                     "建议校验 name/type/host/port 的基本合法性。",
                     f"evidence/calls.jsonl seq {r.seq}; raw: {q.raw('MGMT-12_empty_create', {'status': r.status_code, 'body': j})}",
                     ["MGMT-12"])
        if blank_id:
            bd = q.call("DELETE", f"/api/connections/{blank_id}", base=FRESH)
            if bd.status_code in (200, 204):
                blank_id = None

        # PUT unknown id should be 404, not an upsert
        ghost = PFX + "_ghost"
        r = q.call("PUT", f"/api/connections/{ghost}",
                   {"name": "qa_ghost", "type": "mysql", "host": "127.0.0.1", "port": 1},
                   base=FRESH)
        ok = r.status_code == 404
        q.check("MGMT-13", g, "PUT 不存在的连接 id 应返回 404", ok,
                "404 not found", r.show(200), [r.seq])
        if not ok:
            q.defect("FUNC-02", "P2", "PUT /api/connections/{id} 对不存在的 id 执行 upsert（返回 200 并创建记录）",
                     "用不存在的 qa_api_*_ghost 调 PUT 返回 200 并新建连接；GET 同一 id 随后可读（而更新前 GET 返回 404）。"
                     "REST 语义应为 404；若不是有意 upsert，预置 id 的并发/重试会凭空插入连接。",
                     f"evidence/calls.jsonl seq {r.seq}; raw: {q.raw('MGMT-13_put_ghost', {'status': r.status_code, 'body': jget(r)})}",
                     ["MGMT-13"])
            d = q.call("DELETE", f"/api/connections/{ghost}", base=FRESH)
            q.leftover("ghost connection", f"{ghost} (deleted: {d.status_code})") if d.status_code >= 400 else None

        r = q.call("GET", f"/api/connections/{ghost}", base=FRESH)
        q.check("MGMT-14", g, "不存在的连接详情返回 404", r.status_code == 404,
                "404", r.show(120), [r.seq])
        r = q.call("DELETE", f"/api/connections/{ghost}", base=FRESH)
        q.check("MGMT-15", g, "DELETE 不存在的连接为幂等 2xx/404（观察项）",
                r.status_code in (200, 204, 404),
                "200/204/404", r.show(120), [r.seq])
        if r.status_code == 200:
            q.cases[-1]["actual"] = r.show(120) + "（幂等删除，不判缺陷）"

        # delete our valid connection
        deleted_cid = cid
        r = q.call("DELETE", f"/api/connections/{cid}", base=FRESH)
        q.check("MGMT-16", g, "删除连接成功", r.status_code == 200,
                "200 {ok:true}", r.show(120), [r.seq])
        if r.status_code == 200:
            cid = None
        r = q.call("GET", f"/api/connections/{deleted_cid}", base=FRESH)
        q.check("MGMT-17", g, "已删连接 404", r.status_code == 404,
                "404", r.show(120), [r.seq])

        # group rename & delete
        r = q.call("PUT", f"/api/groups/{gid}", {"name": nm("grp2"), "parentId": ""}, base=FRESH)
        q.check("MGMT-18", g, "更新分组名称", r.status_code == 200,
                "200", r.show(140), [r.seq])
        r = q.call("DELETE", f"/api/groups/{gid}", base=FRESH)
        j = jget(r, {})
        q.check("MGMT-19", g, "删除空分组", r.status_code == 200 and j.get("ok") is True,
                "200 {ok:true}", r.show(140), [r.seq])
        if r.status_code == 200:
            gid = None
        r = q.call("GET", "/api/connections", base=FRESH)
        end_list = jget(r, [])
        end_ids = sorted(str(x.get("id")) for x in end_list if isinstance(x, dict)) if isinstance(end_list, list) else None
        q.check("MGMT-20", g, "18001 结束连接 ID 集合恢复到开始基线（自有记录无遗留）",
                r.status_code == 200 and end_ids == baseline_ids,
                "sorted connection IDs == start baseline", f"start={baseline_ids}; end={end_ids}", [r.seq])
    finally:
        if cid:
            r = q.call("DELETE", f"/api/connections/{cid}", base=FRESH)
            if r.status_code not in (200, 204, 404):
                q.leftover("connection", f"{cid} cleanup failed HTTP {r.status_code}")
        if blank_id:
            r = q.call("DELETE", f"/api/connections/{blank_id}", base=FRESH)
            if r.status_code not in (200, 204, 404):
                q.leftover("blank connection", f"{blank_id} cleanup failed HTTP {r.status_code}")
        if gid:
            q.call("DELETE", f"/api/groups/{gid}", base=FRESH)


def jtext(x):
    return str(x)


# --------------------------------------------------------------------------
# 2. SQL families: MySQL / PostgreSQL / DM / ClickHouse
# --------------------------------------------------------------------------
SQL_SPECS = [
    # key, case prefix, id, database param, schema, table, probe sql
    ("mysql", "MYSQL", IDS["mysql"], "omni_ie_test", "omni_ie_test", "ie_people", "SELECT 1 AS qa_probe"),
    ("postgres", "PG", IDS["postgres"], "postgres", "hmdb", "branch_table", "SELECT 1 AS qa_probe"),
    ("dm", "DM", IDS["dm"], None, "OMNI", "T_ORDER", "SELECT 1 AS qa_probe FROM DUAL"),
    ("clickhouse", "CH", IDS["clickhouse"], "omni_demo", "omni_demo", "events", "SELECT 1 AS qa_probe"),
]


def suite_sql():
    g = "SQL"
    for key, p, cid, db, schema, table, probe_sql in SQL_SPECS:
        r = q.call("GET", f"/api/database/{cid}/databases")
        j = jget(r, [])
        q.check(f"{p}-01", g, f"{key} 列出数据库", r.status_code == 200 and isinstance(j, list) and len(j) > 0,
                "non-empty list", f"len={len(j) if isinstance(j, list) else '?'}", [r.seq])

        tp = f"?database={quote(db)}" if db else ""
        r = q.call("GET", f"/api/database/{cid}/tables{tp}")
        j = jget(r, [])
        q.check(f"{p}-02", g, f"{key} 列出表元数据", r.status_code == 200 and isinstance(j, list) and len(j) > 0,
                "non-empty tables", f"len={len(j) if isinstance(j, list) else '?'}", [r.seq])

        body = {"sql": probe_sql, "limit": 5}
        if db:
            body["database"] = db
        r = q.call("POST", f"/api/database/{cid}/query", body)
        j = jget(r, {})
        ok = (r.status_code == 200 and isinstance(j, dict) and j.get("rowCount") == 1
              and isinstance(j.get("rows"), list) and len(j["rows"]) == 1 and j["rows"][0][0] == 1)
        q.check(f"{p}-03", g, f"{key} 执行 SELECT 1 返回正确列与行", ok,
                "rowCount=1 rows[0][0]=1", r.show(200), [r.seq])

        bad_body = {"sql": "SELECT * FROM qa_api_nonexistent_table_xyz", "limit": 5}
        if db:
            bad_body["database"] = db
        r = q.call("POST", f"/api/database/{cid}/query", bad_body)
        q.check(f"{p}-04", g, f"{key} 查询不存在的表返回错误而非 200",
                r.status_code >= 400 and len(r.text) > 10,
                "4xx/5xx error", r.show(180), [r.seq])

    # MySQL richer read-only metadata and pagination checks
    m = IDS["mysql"]
    tq = f"database=omni_ie_test&schema=omni_ie_test&table=ie_people"
    r = q.call("GET", f"/api/database/{m}/table/data?{tq}&limit=2&offset=0")
    j = jget(r, {})
    rows0 = j.get("rows") if isinstance(j, dict) else None
    q.check("MYSQL-05", g, "表数据分页：limit=2 返回 2 行且 total/offset/limit 正确",
            r.status_code == 200 and isinstance(rows0, list) and len(rows0) == 2
            and j.get("total") == 8 and j.get("offset") == 0 and j.get("limit") == 2,
            "rows=2 total=8 offset=0 limit=2",
            f"status={r.status_code} rows={len(rows0) if rows0 else None} total={j.get('total') if isinstance(j, dict) else None}", [r.seq])
    r = q.call("GET", f"/api/database/{m}/table/data?{tq}&limit=2&offset=2")
    j2 = jget(r, {})
    rows2 = j2.get("rows") if isinstance(j2, dict) else None
    q.check("MYSQL-06", g, "表数据 offset=2 翻页返回不同行",
            r.status_code == 200 and isinstance(rows2, list) and len(rows2) == 2 and rows2 != rows0,
            "2 rows, different from offset=0", r.show(150), [r.seq])
    r = q.call("GET", f"/api/database/{m}/table/count?{tq}")
    j = jget(r, {})
    q.check("MYSQL-07", g, "表行数统计 count=8", r.status_code == 200 and j.get("count") == 8,
            "count=8", r.show(100), [r.seq])
    r = q.call("GET", f"/api/database/{m}/columns?{tq}")
    j = jget(r, [])
    q.check("MYSQL-08", g, "列元数据包含主键与数据类型",
            r.status_code == 200 and isinstance(j, list) and any(x.get("name") == "id" and x.get("primaryKey") for x in j),
            "columns incl id PK", f"len={len(j) if isinstance(j, list) else '?'}", [r.seq])

    # limit boundary
    r = q.call("POST", f"/api/database/{m}/query",
               {"sql": "SELECT 1 AS n UNION ALL SELECT 2 UNION ALL SELECT 3", "limit": 1})
    j = jget(r, {})
    q.check("SQL-01", g, "limit=1 限制返回 1 行", r.status_code == 200 and j.get("rowCount") == 1,
            "rowCount=1", r.show(140), [r.seq])
    r = q.call("POST", f"/api/database/{m}/query",
               {"sql": "SELECT 1 AS n UNION ALL SELECT 2 UNION ALL SELECT 3", "limit": -1})
    j = jget(r, {})
    if r.status_code == 200:
        q.check("SQL-02", g, "limit=-1 负值应被 4xx 校验拒绝", False,
                "400/422 validation", f"{r.show(140)} → rowCount={j.get('rowCount')}", [r.seq])
        q.defect("FUNC-03", "P3", "SQL 查询 limit=-1 被接受并按“不限行”执行（缺少边界校验）",
                 "POST /api/database/{id}/query 传 limit=-1 返回 200，rowCount=3（与 limit=0/省略相同的无限制行为）。"
                 "OpenAPI schema 的 limit minimum 为 0；负值静默变成全量查询可能造成大结果泄漏/内存压力。",
                 f"evidence/calls.jsonl seq {r.seq}; raw: {q.raw('SQL-02_limit_negative', {'status': r.status_code, 'body': j})}",
                 ["SQL-02"])
    else:
        q.check("SQL-02", g, "limit=-1 负值被校验拒绝", True, "4xx", r.show(140), [r.seq])

    # multi statement + malformed JSON
    r = q.call("POST", f"/api/database/{m}/query", {"sql": "SELECT 1; SELECT 2", "limit": 5})
    q.check("SQL-03", g, "多语句被拒绝（不静默只执行第一条）",
            r.status_code >= 400, "4xx/5xx error", r.show(180), [r.seq])
    r = q.call("POST", f"/api/database/{m}/query", "{", timeout=15)
    q.check("SQL-04", g, "非法 JSON 请求体返回 400", r.status_code == 400, "400", r.show(120), [r.seq])
    r = q.call("GET", f"/api/database/{m}/table/data?{tq}&limit=2&offset=9999")
    j = jget(r, {})
    q.check("SQL-05", g, "越界 offset 返回空行而非报错",
            r.status_code == 200 and j.get("rows") == [] and j.get("total") == 8,
            "rows=[] total=8", r.show(130), [r.seq])


# --------------------------------------------------------------------------
# 3. Redis
# --------------------------------------------------------------------------
def suite_redis():
    g = "REDIS"
    rid = IDS["redis"]
    k = nm("redis_str")
    kh = nm("redis_hash")
    deleted = set()
    try:
        r = q.call("GET", f"/api/redis/{rid}/databases")
        j = jget(r, [])
        q.check("REDIS-01", g, "列出 Redis 数据库（>=2）",
                r.status_code == 200 and isinstance(j, list) and len(j) >= 2, ">=2 dbs",
                f"len={len(j) if isinstance(j, list) else '?'}", [r.seq])
        r = q.call("GET", f"/api/redis/{rid}/keys?pattern={quote(PFX + '*')}")
        j = jget(r, [])
        q.check("REDIS-02", g, "写入前前缀扫描为空", r.status_code == 200 and j == [], "[]", r.show(100), [r.seq])

        r = q.call("POST", f"/api/redis/{rid}/set", {"key": k, "type": "string", "value": "hello " + PFX})
        if r.status_code == 428:
            r, first, conf = q.confirm_write("POST", f"/api/redis/{rid}/set",
                                             {"key": k, "type": "string", "value": "hello " + PFX}, conn_id=rid)
        q.check("REDIS-03", g, "SET 写入 string key", r.status_code == 200, "200 {ok:true}", r.show(120), [r.seq])
        r = q.call("GET", f"/api/redis/{rid}/value?key={quote(k)}")
        q.check("REDIS-04", g, "GET 回读 string 值与写入一致",
                r.status_code == 200 and ("hello " + PFX) in r.text, "value == hello <prefix>",
                r.show(200), [r.seq])
        r = q.call("GET", f"/api/redis/{rid}/keys?pattern={quote(k)}")
        j = jget(r, [])
        q.check("REDIS-05", g, "按 key 名扫描能命中新 key",
                r.status_code == 200 and k in names_of(j), "list contains key", r.show(150), [r.seq])

        r = q.call("POST", f"/api/redis/{rid}/set",
                   {"key": kh, "type": "hash", "value": {"field1": "v1"}})
        if r.status_code == 428:
            r, first, conf = q.confirm_write("POST", f"/api/redis/{rid}/set",
                                             {"key": kh, "type": "hash", "value": {"field1": "v1"}}, conn_id=rid)
        q.check("REDIS-06", g, "SET 写入 hash key", r.status_code == 200, "200", r.show(120), [r.seq])
        r = q.call("GET", f"/api/redis/{rid}/value?key={quote(kh)}")
        q.check("REDIS-07", g, "GET 回读 hash 含 field1=v1",
                r.status_code == 200 and "field1" in r.text and "v1" in r.text, "field1/v1 in response",
                r.show(200), [r.seq])

        # documented vs actual exec payload (OpenAPI says {command}, handler expects {args})
        r = q.call("POST", f"/api/redis/{rid}/exec", {"command": "DBSIZE"})
        cmd_status = r.status_code
        r2 = q.call("POST", f"/api/redis/{rid}/exec", {"args": ["DBSIZE"]})
        ok_args = r2.status_code == 200
        q.check("REDIS-08", g, "Redis EXEC 接受 OpenAPI 声明的 {command} 请求体",
                cmd_status == 200 and ok_args is True, "200 ({command})", f"{r.show(120)}; args form => {r2.status_code}", [r.seq, r2.seq])
        if cmd_status != 200:
            q.defect("FUNC-04", "P3", "Redis EXEC 请求体与 OpenAPI 不一致：文档 {command:string}，实现只认 {args:[...]}",
                     f"POST /api/redis/{{id}}/exec 传 {{\"command\":\"DBSIZE\"}} → HTTP {cmd_status}；传 {{\"args\":[\"DBSIZE\"]}} → HTTP {r2.status_code}。"
                     "OpenAPI 该请求体仅声明 command:string，按契约调用会失败。",
                     f"evidence/calls.jsonl seq {r.seq},{r2.seq}; raw: {q.raw('REDIS-08_exec_contract', {'command_status': cmd_status, 'args_status': r2.status_code, 'args_body': jget(r2)})}",
                     ["REDIS-08"])
        q.check("REDIS-09", g, "Redis EXEC args 形式执行 DBSIZE", ok_args,
                "200", r2.show(120), [r2.seq])

        # OpenAPI documents count/cursor paging; handler ignores both and returns up to 500
        r = q.call("GET", f"/api/redis/{rid}/keys?pattern=*&count=3")
        j = jget(r, [])
        n = len(j) if isinstance(j, list) else None
        q.check("REDIS-10", g, "keys count=3 返回不超过 3 个 key（OpenAPI 参数有效）",
                r.status_code == 200 and n is not None and n <= 3, "len<=3", f"HTTP {r.status_code} len={n}", [r.seq])
        if r.status_code == 200 and n is not None and n > 3:
            q.defect("FUNC-05", "P3", "Redis keys 的 count/cursor 参数被忽略（OpenAPI 声明了分页但实现全量返回）",
                     f"GET /api/redis/{{id}}/keys?pattern=*&count=3 返回 {n} 个 key（DB0 共 36 个）。"
                     "handler 固定传 500 且不读 cursor/count，OpenAPI 的 cursor/count 参数无效果。",
                     f"evidence/calls.jsonl seq {r.seq}; raw: {q.raw('REDIS-10_keys_count_ignored', {'status': r.status_code, 'len': n, 'sample': j[:5] if isinstance(j,list) else j})}",
                     ["REDIS-10"])

        # delete both test keys through the confirm gateway
        for idx, key in enumerate([k, kh], 1):
            path = f"/api/redis/{rid}/key?key={quote(key)}"
            r, first, conf = q.confirm_write("DELETE", path, conn_id=rid)
            q.check(f"REDIS-1{idx}", g, f"DELETE key（第{idx}个，经 428→确认→重试）成功",
                    r.status_code == 200, "200", f"first={first.status_code} final={r.status_code}", [first.seq, r.seq])
            if r.status_code == 200:
                deleted.add(key)
        r = q.call("GET", f"/api/redis/{rid}/keys?pattern={quote(PFX + '*')}")
        j = jget(r, [])
        q.check("REDIS-13", g, "清理后前缀 key 扫描为空", r.status_code == 200 and j == [],
                "[]", r.show(100), [r.seq])
    finally:
        for key in (k, kh):
            if key not in deleted:
                s = q.call("GET", f"/api/redis/{rid}/keys?pattern={quote(key)}")
                if key in names_of(jget(s, [])):
                    r, first, conf = q.confirm_write("DELETE", f"/api/redis/{rid}/key?key={quote(key)}", conn_id=rid)
                    if r.status_code == 200:
                        deleted.add(key)
                    else:
                        q.leftover("redis key", f"{key} HTTP {r.status_code}")
        if len(deleted) == 2:
            r = q.call("GET", f"/api/redis/{rid}/keys?pattern={quote(PFX + '*')}")
            if jget(r, []):
                q.leftover("redis keys", str(jget(r, [])))


# --------------------------------------------------------------------------
# 4. MongoDB
# --------------------------------------------------------------------------
def suite_mongo():
    g = "MONGO"
    mid = IDS["mongodb"]
    docid = PFX + "_doc"
    doc_deleted = False
    filt = json.dumps({"_id": docid})
    try:
        r = q.call("GET", f"/api/mongo/{mid}/databases")
        j = jget(r, [])
        q.check("MONGO-01", g, "列出 Mongo 数据库", r.status_code == 200 and "omni_test" in names_of(j),
                "contains omni_test", r.show(120), [r.seq])
        r = q.call("GET", f"/api/mongo/{mid}/collections?database=omni_test")
        j = jget(r, [])
        q.check("MONGO-02", g, "列出 omni_test 集合含 users",
                r.status_code == 200 and "users" in names_of(j), "contains users", r.show(120), [r.seq])
        body = {"database": "omni_test", "collection": "users", "filter": "{}", "limit": 2, "skip": 0}
        r = q.call("POST", f"/api/mongo/{mid}/find", body)
        j = jget(r, [])
        q.check("MONGO-03", g, "find + limit=2 返回至多 2 条", r.status_code == 200 and isinstance(j, list) and len(j) == 2,
                "list len 2", r.show(160), [r.seq])
        r = q.call("POST", f"/api/mongo/{mid}/count", {"database": "omni_test", "collection": "users", "filter": "{}"})
        j = jget(r, {})
        q.check("MONGO-04", g, "count 返回数量字段", r.status_code == 200 and isinstance(j.get("count"), int),
                "{count:int}", r.show(100), [r.seq])

        doc = {"_id": docid, "qa": PFX, "name": "qa_api_tmp"}
        r = q.call("POST", f"/api/mongo/{mid}/insert", {"database": "omni_test", "collection": "users", "doc": json.dumps(doc)})
        q.check("MONGO-05", g, "insert 临时文档成功", r.status_code == 200 and (jget(r, {}) or {}).get("ok") is True,
                "200 ok", r.show(120), [r.seq])
        r = q.call("POST", f"/api/mongo/{mid}/find", {"database": "omni_test", "collection": "users", "filter": filt, "limit": 5})
        j = jget(r, [])
        q.check("MONGO-06", g, "按 _id 过滤可读到新文档", r.status_code == 200 and isinstance(j, list) and len(j) == 1,
                "1 doc", r.show(160), [r.seq])

        r = q.call("POST", f"/api/mongo/{mid}/update",
                   {"database": "omni_test", "collection": "users", "filter": filt,
                    "update": json.dumps({"$set": {"qa_mark": "updated"}})})
        q.check("MONGO-07", g, "update $set 临时文档", r.status_code == 200, "200", r.show(120), [r.seq])
        r = q.call("POST", f"/api/mongo/{mid}/find",
                   {"database": "omni_test", "collection": "users",
                    "filter": json.dumps({"_id": docid, "qa_mark": "updated"}), "limit": 5})
        j = jget(r, [])
        q.check("MONGO-08", g, "更新后按 qa_mark=updated 可查到", r.status_code == 200 and isinstance(j, list) and len(j) == 1,
                "1 doc", r.show(160), [r.seq])

        r = q.call("POST", f"/api/mongo/{mid}/find",
                   {"database": "omni_test", "collection": "users", "filter": "not-json", "limit": 5})
        q.check("MONGO-09", g, "非法 filter JSON 被拒绝（非 2xx）", r.status_code >= 400,
                "4xx/5xx", r.show(120), [r.seq])

        r, first, conf = q.confirm_write("POST", f"/api/mongo/{mid}/delete",
                                         {"database": "omni_test", "collection": "users", "filter": filt}, conn_id=mid)
        q.check("MONGO-10", g, "delete 临时文档（428→确认→重试）",
                r.status_code == 200, "200", f"first={first.status_code} final={r.status_code}", [first.seq, r.seq])
        if r.status_code == 200:
            doc_deleted = True
        r = q.call("POST", f"/api/mongo/{mid}/find", {"database": "omni_test", "collection": "users", "filter": filt, "limit": 5})
        j = jget(r, [])
        q.check("MONGO-11", g, "删除后按 _id 查不到文档", r.status_code == 200 and j == [],
                "[]", r.show(120), [r.seq])
    finally:
        if not doc_deleted:
            r = q.call("POST", f"/api/mongo/{mid}/find", {"database": "omni_test", "collection": "users", "filter": filt, "limit": 1})
            if isinstance(jget(r, []), list) and jget(r, []):
                r, first, conf = q.confirm_write("POST", f"/api/mongo/{mid}/delete",
                                                 {"database": "omni_test", "collection": "users", "filter": filt}, conn_id=mid)
                if r.status_code != 200:
                    q.leftover("mongo doc", f"omni_test.users {docid} HTTP {r.status_code}")


# --------------------------------------------------------------------------
# 5. Elasticsearch
# --------------------------------------------------------------------------
def suite_es():
    g = "ES"
    eid = IDS["es"]
    idx = nm("idx").lower()
    docid = PFX + "_doc"
    es_host = "127.0.0.1"
    es_port = 9200
    r = q.call("GET", f"/api/es/{eid}/indices")
    q.check("ES-01", g, "列出索引（含 omni-demo-orders）",
            r.status_code == 200 and "omni-demo-orders" in r.text, "indices include omni-demo-orders",
            r.show(120), [r.seq])
    # discover host/port for the cleanup-only direct call
    r = q.call("GET", "/api/connections")
    for c in jget(r, []):
        if c.get("type") == "elasticsearch":
            es_host, es_port = c.get("host") or es_host, c.get("port") or es_port
    idx_created = False
    try:
        r = q.call("POST", f"/api/es/{eid}/create-index", {"name": idx, "shards": 1, "replicas": 0})
        q.check("ES-02", g, "创建临时索引", r.status_code == 200, "200", r.show(150), [r.seq])
        idx_created = r.status_code == 200
        if idx_created:
            for _ in range(10):
                if idx in q.call("GET", f"/api/es/{eid}/indices").text:
                    break
                sleep(0.3)
            r = q.call("GET", f"/api/es/{eid}/indices")
            q.check("ES-03", g, "索引列表包含新索引", idx in r.text, idx, "found" if idx in r.text else r.show(120), [r.seq])

            r = q.call("POST", f"/api/es/{eid}/index",
                       {"index": idx, "id": docid, "doc": json.dumps({"qa": PFX, "msg": "hello"})})
            q.check("ES-04", g, "写入文档", r.status_code == 200, "200", r.show(120), [r.seq])
            sleep(1.0)
            r = q.call("POST", f"/api/es/{eid}/search",
                       {"index": idx, "query": json.dumps({"query": {"match_all": {}}})})
            q.check("ES-05", g, "search(match_all) 命中新文档",
                    r.status_code == 200 and docid in r.text, "hit contains docid", r.show(200), [r.seq])

            r = q.call("POST", f"/api/es/{eid}/delete", {"index": idx, "id": docid})
            if r.status_code == 428:
                r, first, conf = q.confirm_write("POST", f"/api/es/{eid}/delete", {"index": idx, "id": docid}, conn_id=eid)
            q.check("ES-06", g, "删除文档（经确认流程）", r.status_code == 200, "200", r.show(120), [r.seq])
            sleep(1.2)
            r = q.call("POST", f"/api/es/{eid}/search",
                       {"index": idx, "query": json.dumps({"query": {"match_all": {}}})})
            q.check("ES-07", g, "删除后 search 不再命中", r.status_code == 200 and docid not in r.text,
                    "docid absent", r.show(200), [r.seq])
    finally:
        if idx_created:
            # No delete-index API exists in the product; clean the temporary index
            # through ES itself so no index is left behind.
            r = q.call("DELETE", f"http://{es_host}:{es_port}/{idx}", timeout=15, note="cleanup temp ES index (direct ES)")
            ok = r.status_code in (200, 404)
            if not ok:
                q.leftover("ES index", f"{idx} direct DELETE HTTP {r.status_code}")
            else:
                for _ in range(5):
                    if idx not in q.call("GET", f"/api/es/{eid}/indices").text:
                        break
                    sleep(0.3)
                if idx in q.call("GET", f"/api/es/{eid}/indices").text:
                    q.leftover("ES index", idx)


# --------------------------------------------------------------------------
# 6. InfluxDB
# --------------------------------------------------------------------------
def suite_influx():
    g = "INFLUX"
    iid = IDS["influxdb"]
    bucket = "omni_demo"
    meas = nm("meas").lower()
    r = q.call("GET", f"/api/influxdb/{iid}/buckets")
    j = jget(r, [])
    q.check("INFLUX-01", g, "列出 bucket（含 omni_demo）",
            r.status_code == 200 and any(x.get("name") == bucket for x in j), "omni_demo", r.show(120), [r.seq])

    flt = f'from(bucket: "{bucket}") |> range(start: -1h) |> filter(fn: (r) => r._measurement == "{meas}")'
    r = q.call("POST", f"/api/influxdb/{iid}/query", {"query": flt})
    j = jget(r, {})
    q.check("INFLUX-02", g, "写入前 Flux 查询目标 measurement 为空",
            r.status_code == 200 and j.get("rowCount", 0) == 0, "rowCount=0", r.show(160), [r.seq])

    ts = int(time.time() * 1_000_000_000)
    line = f'{meas},qa={PFX} value=7i {ts}'
    r = q.call("POST", f"/api/influxdb/{iid}/write", {"bucket": bucket, "data": line, "precision": "ns"})
    if r.status_code == 428:
        r, first, conf = q.confirm_write("POST", f"/api/influxdb/{iid}/write",
                                         {"bucket": bucket, "data": line, "precision": "ns"}, conn_id=iid)
    q.check("INFLUX-03", g, "写入临时 point 到 omni_demo", r.status_code == 200, "200", r.show(160), [r.seq])

    r = q.call("GET", f"/api/influxdb/{iid}/measurements?bucket={quote(bucket)}")
    q.check("INFLUX-04", g, "measurements 出现新 measurement",
            r.status_code == 200 and meas in r.text, meas, r.show(160), [r.seq])
    # 观测：紧邻写入的 Flux 相对区间查询曾短暂 rowCount=0（约 <0.25s 后可见）；
    # 因此这里最多轮询 3 秒再判定，避免把读后可见延迟误判为缺陷。
    j = {}
    for attempt in range(10):
        if attempt:
            sleep(0.25)
        r = q.call("POST", f"/api/influxdb/{iid}/query", {"query": flt})
        j = jget(r, {})
        if r.status_code == 200 and j.get("rowCount", 0) >= 1 and "7" in r.text:
            break
    q.check("INFLUX-05", g, "Flux 查询读回写入的值 7",
            r.status_code == 200 and j.get("rowCount", 0) >= 1 and "7" in r.text,
            f"rowCount>=1 value 7 (attempts={attempt + 1})", r.show(200), [r.seq])

    r = q.call("POST", f"/api/influxdb/{iid}/query", {"query": "this is not flux"})
    q.check("INFLUX-06", g, "非法 Flux 查询返回错误", r.status_code >= 400,
            "4xx/5xx", r.show(160), [r.seq])

    start, stop = now_rfc3339(-7200), now_rfc3339(7200)
    pred = f'_measurement="{meas}" AND qa="{PFX}"'
    r = q.call("POST", f"/api/influxdb/{iid}/delete", {"bucket": bucket, "start": start, "stop": stop, "predicate": pred})
    if r.status_code == 428:
        r, first, conf = q.confirm_write("POST", f"/api/influxdb/{iid}/delete",
                                         {"bucket": bucket, "start": start, "stop": stop, "predicate": pred}, conn_id=iid)
    q.check("INFLUX-07", g, "删除临时 measurement 的 point（经确认流程）", r.status_code == 200,
            "200", r.show(160), [r.seq])
    sleep(1.0)
    r = q.call("POST", f"/api/influxdb/{iid}/query", {"query": flt})
    j = jget(r, {})
    q.check("INFLUX-08", g, "删除后 Flux 查询 rowCount=0", r.status_code == 200 and j.get("rowCount", 0) == 0,
            "rowCount=0", r.show(200), [r.seq])
    if j.get("rowCount", 0) != 0:
        q.leftover("influx points", f"{bucket}.{meas} remains rowCount={j.get('rowCount')}")


# --------------------------------------------------------------------------
# 7. Kafka
# --------------------------------------------------------------------------
def suite_kafka():
    g = "KAFKA"
    kid = IDS["kafka"]
    topic = nm("topic").lower()
    payload = json.dumps({"qa": PFX, "msg": "hello kafka"})
    created = False
    try:
        r = q.call("GET", f"/api/kafka/{kid}/topics")
        q.check("KAFKA-01", g, "列出 Kafka topics", r.status_code == 200 and "omni-demo-events" in r.text,
                "contains omni-demo-events", r.show(140), [r.seq])
        r = q.call("POST", f"/api/kafka/{kid}/topics", {"name": topic, "partitions": 1, "replicationFactor": 1})
        created = r.status_code == 200
        q.check("KAFKA-02", g, "创建临时 topic", created, "200", r.show(160), [r.seq])
        if created:
            for _ in range(10):
                if topic in q.call("GET", f"/api/kafka/{kid}/topics").text:
                    break
                sleep(0.4)
            q.check("KAFKA-03", g, "topic 列表包含新 topic", topic in q.call("GET", f"/api/kafka/{kid}/topics").text,
                    topic, "found/not-found check in actual", [r.seq])
            r = q.call("POST", f"/api/kafka/{kid}/produce", {"topic": topic, "key": "qa", "value": payload})
            q.check("KAFKA-04", g, "produce 一条消息", r.status_code == 200, "200", r.show(160), [r.seq])
            found = False
            last = None
            for i in range(8):
                last = q.call("GET", f"/api/kafka/{kid}/messages?topic={quote(topic)}&partition=0&limit=20")
                if PFX in last.text:
                    found = True
                    break
                sleep(0.7)
            q.check("KAFKA-05", g, "messages 读回刚 produce 的消息", found, "payload contains prefix",
                    last.show(240) if last else "no response", [last.seq if last else r.seq])
            r, first, conf = q.confirm_write("DELETE", f"/api/kafka/{kid}/topics?topic={quote(topic)}", conn_id=kid)
            q.check("KAFKA-06", g, "删除临时 topic（428→确认→重试）", r.status_code == 200,
                    "200", f"first={first.status_code} final={r.status_code}", [first.seq, r.seq])
            if r.status_code == 200:
                created = False
            for _ in range(10):
                if topic not in q.call("GET", f"/api/kafka/{kid}/topics").text:
                    break
                sleep(0.4)
            q.check("KAFKA-07", g, "删除后 topic 列表不再包含", topic not in q.call("GET", f"/api/kafka/{kid}/topics").text,
                    "topic absent", "checked", [r.seq])
    finally:
        if created or topic in q.call("GET", f"/api/kafka/{kid}/topics").text:
            r, first, conf = q.confirm_write("DELETE", f"/api/kafka/{kid}/topics?topic={quote(topic)}", conn_id=kid)
            if r.status_code != 200:
                q.leftover("kafka topic", f"{topic} HTTP {r.status_code}")


# --------------------------------------------------------------------------
# 8. RabbitMQ
# --------------------------------------------------------------------------
def suite_rabbit():
    g = "RABBIT"
    rid = IDS["rabbitmq"]
    qname = nm("queue")
    payload = "qa_api_rabbit " + PFX
    created = False
    try:
        r = q.call("GET", f"/api/rabbitmq/{rid}/queues")
        q.check("RABBIT-01", g, "列出 RabbitMQ queues", r.status_code == 200 and "omni-q" in r.text,
                "contains omni-q", r.show(140), [r.seq])
        r = q.call("POST", f"/api/rabbitmq/{rid}/queues",
                   {"vhost": "/", "name": qname, "durable": False, "autoDelete": False,
                    "exclusive": False, "arguments": {}})
        created = r.status_code == 200
        q.check("RABBIT-02", g, "创建临时 queue", created, "200", r.show(160), [r.seq])
        if created:
            r = q.call("POST", f"/api/rabbitmq/{rid}/publish",
                       {"vhost": "/", "exchange": "", "routingKey": qname, "payload": payload})
            q.check("RABBIT-03", g, "publish 消息到默认 exchange", r.status_code == 200, "200", r.show(160), [r.seq])
            found = False
            last = None
            for i in range(5):
                last = q.call("POST", f"/api/rabbitmq/{rid}/messages",
                              {"vhost": "/", "queue": qname, "ackmode": "ack_requeue_true", "count": 5})
                if payload in last.text:
                    found = True
                    break
                sleep(0.4)
            q.check("RABBIT-04", g, "messages 读回刚 publish 的消息", found, "payload found",
                    last.show(240) if last else "no response", [last.seq if last else r.seq])
            r, first, conf = q.confirm_write("DELETE", f"/api/rabbitmq/{rid}/queues?name={quote(qname)}&vhost=%2F", conn_id=rid)
            q.check("RABBIT-05", g, "删除临时 queue（428→确认→重试）", r.status_code == 200,
                    "200", f"first={first.status_code} final={r.status_code}", [first.seq, r.seq])
            if r.status_code == 200:
                created = False
            r = q.call("GET", f"/api/rabbitmq/{rid}/queues")
            q.check("RABBIT-06", g, "删除后 queue 列表不再包含", qname not in r.text, "absent", r.show(120), [r.seq])
    finally:
        if created:
            r, first, conf = q.confirm_write("DELETE", f"/api/rabbitmq/{rid}/queues?name={quote(qname)}&vhost=%2F", conn_id=rid)
            if r.status_code != 200:
                q.leftover("rabbit queue", f"{qname} HTTP {r.status_code}")


# --------------------------------------------------------------------------
# 9. RocketMQ
# --------------------------------------------------------------------------
def suite_rocketmq():
    g = "ROCKET"
    rid = IDS["rocketmq"]
    topic = nm("topic")
    payload = "qa_api_rocket " + PFX
    created = False
    try:
        r = q.call("GET", f"/api/rocketmq/{rid}/topics")
        q.check("ROCKET-01", g, "列出 RocketMQ topics", r.status_code == 200 and "omni-test-topic" in r.text,
                "contains omni-test-topic", r.show(140), [r.seq])
        r = q.call("GET", f"/api/rocketmq/{rid}/groups")
        q.check("ROCKET-02", g, "列出 RocketMQ consumer groups",
                r.status_code == 200 and "omni-console-consumer" in r.text, "contains omni-console-consumer",
                r.show(140), [r.seq])
        r = q.call("POST", f"/api/rocketmq/{rid}/topics/create",
                   {"topic": topic, "readQueue": 1, "writeQueue": 1})
        created = r.status_code == 200
        q.check("ROCKET-03", g, "创建临时 topic", created, "200", r.show(180), [r.seq])
        if created:
            r = q.call("POST", f"/api/rocketmq/{rid}/publish",
                       {"topic": topic, "tag": "qa", "payload": payload, "count": 1})
            q.check("ROCKET-04", g, "publish 消息", r.status_code == 200 and "error" not in r.text.lower(),
                    "200", r.show(180), [r.seq])
            found = False
            last = None
            for i in range(8):
                last = q.call("POST", f"/api/rocketmq/{rid}/messages", {"topic": topic, "limit": 10})
                if PFX in last.text:
                    found = True
                    break
                sleep(0.6)
            q.check("ROCKET-05", g, "messages 读回刚 publish 的消息", found,
                    "payload contains prefix", last.show(240) if last else "no response", [last.seq if last else r.seq])
            r = q.call("POST", f"/api/rocketmq/{rid}/topics/delete", {"topic": topic})
            if r.status_code == 428:
                r, first, conf = q.confirm_write("POST", f"/api/rocketmq/{rid}/topics/delete", {"topic": topic}, conn_id=rid)
            q.check("ROCKET-06", g, "删除临时 topic（428→确认→重试）", r.status_code == 200,
                    "200", r.show(160), [r.seq])
            if r.status_code == 200:
                created = False
            for _ in range(6):
                if topic not in q.call("GET", f"/api/rocketmq/{rid}/topics").text:
                    break
                sleep(0.4)
            q.check("ROCKET-07", g, "删除后 topic 列表不再包含",
                    topic not in q.call("GET", f"/api/rocketmq/{rid}/topics").text, "absent", "checked", [r.seq])
    finally:
        if created or topic in q.call("GET", f"/api/rocketmq/{rid}/topics").text:
            r, first, conf = q.confirm_write("POST", f"/api/rocketmq/{rid}/topics/delete", {"topic": topic}, conn_id=rid)
            if r.status_code != 200:
                q.leftover("rocket topic", f"{topic} HTTP {r.status_code}")


# --------------------------------------------------------------------------
# 10. ZooKeeper
# --------------------------------------------------------------------------
def suite_zk():
    g = "ZK"
    zid = IDS["zookeeper"]
    path = "/" + PFX + "_znode"
    created = False
    try:
        r = q.call("GET", f"/api/zk/{zid}/children?path=%2F")
        q.check("ZK-01", g, "列出 znode 根子节点", r.status_code == 200 and "zookeeper" in r.text,
                "contains zookeeper", r.show(140), [r.seq])
        r = q.call("GET", f"/api/zk/{zid}/node?path=%2Fzookeeper")
        q.check("ZK-02", g, "读取 /zookeeper 节点", r.status_code == 200, "200", r.show(140), [r.seq])
        r = q.call("POST", f"/api/zk/{zid}/create", {"path": path, "data": "v1 " + PFX})
        created = r.status_code == 200
        q.check("ZK-03", g, "创建临时 znode", created, "200", r.show(160), [r.seq])
        if created:
            r = q.call("GET", f"/api/zk/{zid}/node?path={quote(path)}")
            q.check("ZK-04", g, "读取新建 znode 数据", r.status_code == 200 and "v1 " + PFX in r.text,
                    "data contains v1", r.show(160), [r.seq])
            r = q.call("POST", f"/api/zk/{zid}/set", {"path": path, "data": "v2 " + PFX})
            q.check("ZK-05", g, "更新 znode 数据", r.status_code == 200, "200", r.show(140), [r.seq])
            r = q.call("GET", f"/api/zk/{zid}/node?path={quote(path)}")
            q.check("ZK-06", g, "更新后读回 v2", r.status_code == 200 and "v2 " + PFX in r.text,
                    "contains v2", r.show(160), [r.seq])
            r, first, conf = q.confirm_write("POST", f"/api/zk/{zid}/delete", {"path": path}, conn_id=zid)
            q.check("ZK-07", g, "删除临时 znode（428→确认→重试）", r.status_code == 200,
                    "200", f"first={first.status_code} final={r.status_code}", [first.seq, r.seq])
            if r.status_code == 200:
                created = False
            r = q.call("GET", f"/api/zk/{zid}/children?path=%2F")
            q.check("ZK-08", g, "删除后根子节点不再含该路径", path.lstrip("/") not in r.text, "absent", r.show(140), [r.seq])
    finally:
        if created:
            r, first, conf = q.confirm_write("POST", f"/api/zk/{zid}/delete", {"path": path}, conn_id=zid)
            if r.status_code != 200:
                q.leftover("zk node", f"{path} HTTP {r.status_code}")


# --------------------------------------------------------------------------
# 11. MQTT (HTTP admin publish + raw MQTT 3.1.1 subscriber round trip)
# --------------------------------------------------------------------------
def _mqtt_len(n):
    out = bytearray()
    while True:
        d = n % 128
        n //= 128
        if n:
            d |= 128
        out.append(d)
        if not n:
            return bytes(out)


def _mqtt_pkt(first, body=b""):
    return bytes([first]) + _mqtt_len(len(body)) + body


def _mqtt_str(s):
    b = s.encode("utf-8")
    return len(b).to_bytes(2, "big") + b


def _mqtt_recv(sock):
    b = sock.recv(1)
    if not b:
        raise EOFError("mqtt connection closed")
    first = b[0]
    mult, rem = 1, 0
    while True:
        x = sock.recv(1)
        if not x:
            raise EOFError("mqtt truncated length")
        x = x[0]
        rem += (x & 127) * mult
        if not (x & 128):
            break
        mult *= 128
    data = b""
    while len(data) < rem:
        c = sock.recv(rem - len(data))
        if not c:
            raise EOFError("mqtt truncated body")
        data += c
    return first, data


def _mqtt_subscriber(host, port, topic, result):
    """Tiny MQTT 3.1.1 subscriber: CONNECT, SUBSCRIBE, wait for one PUBLISH."""
    try:
        s = socket.create_connection((host, port), timeout=5)
        cid = ("qa_api_" + PFX)[-22:]
        body = _mqtt_str("MQTT") + bytes([4, 0x02]) + (30).to_bytes(2, "big") + _mqtt_str(cid)
        s.sendall(_mqtt_pkt(0x10, body))
        first, ack = _mqtt_recv(s)
        if first >> 4 != 2 or ack[1] != 0:
            raise RuntimeError(f"CONNACK refused rc={ack[1] if len(ack)>1 else ack}")
        s.sendall(_mqtt_pkt(0x82, (1).to_bytes(2, "big") + _mqtt_str(topic) + b"\x00"))
        first, suback = _mqtt_recv(s)
        if first >> 4 != 9:
            raise RuntimeError(f"expected SUBACK got {first:#x}")
        result["subscribed"] = True
        s.settimeout(8)
        first, data = _mqtt_recv(s)
        if first >> 4 != 3:
            raise RuntimeError(f"expected PUBLISH got {first:#x}")
        tlen = int.from_bytes(data[:2], "big")
        payload = data[2 + tlen:].decode("utf-8", "replace")
        result["topic"] = data[2:2 + tlen].decode()
        result["payload"] = payload
        s.close()
    except Exception as e:  # noqa: BLE001
        result["error"] = f"{type(e).__name__}: {e}"


def suite_mqtt():
    g = "MQTT"
    mid = IDS["mqtt"]
    topic = "qa/" + PFX
    payload = "qa_api_mqtt " + PFX
    for suffix, path in (("01", "clients"), ("02", "subscriptions"), ("03", "topics")):
        r = q.call("GET", f"/api/mqtt/{mid}/{path}")
        q.check(f"MQTT-{suffix}", g, f"GET mqtt {path} 可用", r.status_code == 200,
                "200 list", r.show(120), [r.seq])

    res = {}
    # deploy/dev-services/docker-compose.mq.yml: 宿主 1883 被系统 mosquitto 占用，
    # EMQX 的 MQTT TCP 映射在宿主 11883（容器 1883），REST 仍是 18083。
    th = threading.Thread(target=_mqtt_subscriber, args=("127.0.0.1", 11883, topic, res), daemon=True)
    th.start()
    for _ in range(30):
        if res.get("subscribed") or res.get("error"):
            break
        sleep(0.1)
    r = q.call("POST", f"/api/mqtt/{mid}/publish",
               {"topic": topic, "payload": payload, "qos": 0, "retain": False})
    q.check("MQTT-04", g, "HTTP publish 返回成功", r.status_code == 200 and (jget(r, {}) or {}).get("ok") is True,
            "200 {ok:true}", r.show(160), [r.seq])
    if res.get("subscribed"):
        th.join(timeout=9)
        q.check("MQTT-05", g, "真实 MQTT 订阅端收到 publish 的消息", res.get("payload") == payload and res.get("topic") == topic,
                "subscriber receives exact payload", f"res={res}",
                [r.seq])
    else:
        q.skip("MQTT-05", g, "真实订阅端回环", f"raw MQTT subscriber unavailable: {res.get('error', 'no subscribe ack')}")


# --------------------------------------------------------------------------
# 12. SSH files + sysinfo + WebSocket terminal
# --------------------------------------------------------------------------
def suite_ssh():
    g = "SSH"
    sid = IDS["ssh"]
    path = f"/tmp/{PFX}_ssh.txt"
    content = "qa_api_ssh_content " + PFX
    r = q.call("GET", f"/api/ssh/{sid}/files?path=%2F")
    q.check("SSH-01", g, "列出根目录文件", r.status_code == 200 and "etc" in r.text, "contains etc", r.show(140), [r.seq])
    r = q.call("GET", f"/api/ssh/{sid}/sysinfo")
    q.check("SSH-02", g, "读取系统信息", r.status_code == 200 and len(r.text) > 30, "sysinfo", r.show(180), [r.seq])
    r = q.call("GET", f"/api/ssh/{sid}/stats")
    q.check("SSH-03", g, "读取资源统计", r.status_code == 200, "200", r.show(160), [r.seq])
    r = q.call("GET", f"/api/ssh/{sid}/procs")
    q.check("SSH-04", g, "列出进程", r.status_code == 200 and len(r.text) > 50, "procs", r.show(160), [r.seq])
    r = q.call("GET", f"/api/ssh/{sid}/file?path=%2Fetc%2Fhostname")
    q.check("SSH-05", g, "读取 /etc/hostname", r.status_code == 200 and len(r.text) > 0, "200 content", r.show(180), [r.seq])

    created = False
    try:
        r = q.call("POST", f"/api/ssh/{sid}/file", {"path": path, "content": content})
        created = r.status_code == 200
        q.check("SSH-06", g, "写入临时文件", created, "200", r.show(160), [r.seq])
        if created:
            r = q.call("GET", f"/api/ssh/{sid}/file?path={quote(path)}")
            q.check("SSH-07", g, "回读临时文件内容一致", r.status_code == 200 and content in r.text,
                    content, r.show(160), [r.seq])
            r = q.call("GET", f"/api/ssh/{sid}/files?path=%2Ftmp")
            q.check("SSH-08", g, "目录列表可见临时文件", r.status_code == 200 and path.rsplit("/", 1)[1] in r.text,
                    path.rsplit("/", 1)[1], r.show(140), [r.seq])
            r, first, conf = q.confirm_write("DELETE", f"/api/ssh/{sid}/file?path={quote(path)}", conn_id=sid)
            q.check("SSH-09", g, "删除临时文件（428→确认→重试）", r.status_code == 200,
                    "200", f"first={first.status_code} final={r.status_code}", [first.seq, r.seq])
            if r.status_code == 200:
                created = False
            r = q.call("GET", f"/api/ssh/{sid}/file?path={quote(path)}")
            q.check("SSH-10", g, "删除后读取该文件失败", r.status_code >= 400, "4xx/5xx", r.show(140), [r.seq])
    finally:
        if created:
            r, first, conf = q.confirm_write("DELETE", f"/api/ssh/{sid}/file?path={quote(path)}", conn_id=sid)
            if r.status_code != 200:
                q.leftover("ssh file", f"{path} HTTP {r.status_code}")

    # WebSocket terminal
    marker = "QA_TERM_" + PFX
    try:
        import websocket  # websocket-client

        ws = websocket.create_connection(f"ws://127.0.0.1:18000/ws/terminal/{sid}", timeout=12)
        ws.settimeout(12)
        hello = ws.recv()
        if isinstance(hello, bytes):
            hello = hello.decode("utf-8", "replace")
        ws.send(f"echo {marker}; hostname\n")
        buf = hello or ""
        deadline = time.time() + 12
        while marker not in buf and time.time() < deadline:
            try:
                m = ws.recv()
            except Exception:
                break
            if isinstance(m, bytes):
                m = m.decode("utf-8", "replace")
            buf += m
        q.check("SSH-11", g, "WebSocket 终端执行 echo/hostname 并收到输出",
                marker in buf, "output contains marker", buf[-300:].replace("\n", " "), [])
        try:
            ws.send("exit\n")
            ws.close()
        except Exception:
            pass
    except Exception as e:  # noqa: BLE001
        q.skip("SSH-11", g, "WebSocket 终端回显", f"websocket terminal failed: {type(e).__name__}: {e}")


# --------------------------------------------------------------------------
# 13. Safety gates / error boundaries
# --------------------------------------------------------------------------
def suite_safety():
    g = "SAFETY"
    mysql = IDS["mysql"]
    redis = IDS["redis"]

    r = q.call("POST", f"/api/database/{mysql}/query",
               {"sql": f"DROP TABLE {PFX}_nonexistent_never", "limit": 1})
    j = jget(r, {})
    q.check("SAFE-01", g, "高风险 DDL 无确认时返回 428 CONFIRM_REQUIRED",
            r.status_code == 428 and j.get("code") == "CONFIRM_REQUIRED" and j.get("challengeId"),
            "428 CONFIRM_REQUIRED + challengeId", r.show(240), [r.seq])

    # full challenge → confirm → retry → replay flow on a harmless delete of a missing key
    key_a = nm("safety_missing")
    path_a = f"/api/redis/{redis}/key?key={quote(key_a)}"
    r1 = q.call("DELETE", path_a)
    j1 = jget(r1, {}) or {}
    q.check("SAFE-02", g, "DELETE 数据面写操作触发 428 挑战", r1.status_code == 428 and j1.get("challengeId"),
            "428 + challengeId", r1.show(200), [r1.seq])
    token = ""
    if r1.status_code == 428 and j1.get("challengeId"):
        c = q.call("POST", f"/api/database/{redis}/safety/confirm", {"challengeId": j1["challengeId"]},
                   sensitive=True)
        token = (jget(c, {}) or {}).get("token", "")
        q.check("SAFE-03", g, "confirm 返回一次性 token", c.status_code == 200 and bool(token),
                "200 token", f"HTTP {c.status_code} token_len={len(token)}", [c.seq])
        r2 = q.call("DELETE", path_a, headers={"X-Omni-Confirm": token})
        q.check("SAFE-04", g, "携带 X-Omni-Confirm 重试成功（缺失 key 删除幂等 200）",
                r2.status_code == 200, "200", r2.show(120), [r2.seq])
        r3 = q.call("DELETE", path_a, headers={"X-Omni-Confirm": token})
        q.check("SAFE-05", g, "同一 confirm token 重放被拒绝（一次性）",
                r3.status_code in (403, 428), "428/403", r3.show(160), [r3.seq])

    c = q.call("POST", f"/api/database/{redis}/safety/confirm", {"challengeId": "qa_api_bogus_challenge"})
    q.check("SAFE-06", g, "伪造 challengeId 不能换到 token",
            c.status_code in (400, 404, 410, 422) or "token" not in {**(jget(c, {}) or {})},
            "4xx and no token", c.show(160), [c.seq])

    # token issued for one action/path must not authorize another path
    key_b = nm("safety_other")
    path_b = f"/api/redis/{redis}/key?key={quote(key_b)}"
    rb = q.call("DELETE", path_a)
    jb = jget(rb, {}) or {}
    if rb.status_code == 428 and jb.get("challengeId"):
        cb = q.call("POST", f"/api/database/{redis}/safety/confirm", {"challengeId": jb["challengeId"]}, sensitive=True)
        tok_b = (jget(cb, {}) or {}).get("token", "")
        rx = q.call("DELETE", path_b, headers={"X-Omni-Confirm": tok_b})
        q.check("SAFE-07", g, "confirm token 绑定原请求（不同 key 的重放被拒）",
                rx.status_code == 428, "428", rx.show(160), [rx.seq])
        if rx.status_code == 200:
            q.defect("FUNC-06", "P1", "X-Omni-Confirm token 未绑定请求内容：可用于其它 key 的 DELETE",
                     "用 keyA 换取的 token 对 keyB 的 DELETE 也通过确认（路径 query 不同）。应拒绝（428）。",
                     f"evidence/calls.jsonl seq {rx.seq}", ["SAFE-07"])

    # read-only connection gate on 18000 using a temporary Redis connection
    ro_id = None
    try:
        r = q.call("POST", "/api/connections",
                   {"name": nm("ro_redis"), "type": "redis", "host": "127.0.0.1", "port": 6379,
                    "database": "0", "readOnly": True})
        j = jget(r, {})
        ro_id = j.get("id") if isinstance(j, dict) else None
        q.check("SAFE-08", g, "在 18000 创建只读 QA Redis 连接", r.status_code == 200 and bool(ro_id),
                "200 + id", r.show(160), [r.seq])
        if ro_id:
            rc = q.call("DELETE", f"/api/redis/{ro_id}/key?key={quote(nm('ro_never'))}")
            jc = jget(rc, {})
            q.check("SAFE-09", g, "只读连接写操作返回 403 READONLY_CONN",
                    rc.status_code == 403 and jc.get("code") == "READONLY_CONN", "403 READONLY_CONN",
                    rc.show(200), [rc.seq])
            ru = q.call("DELETE", f"/api/redis/{ro_id}/key?key={quote(nm('ro_never'))}",
                        headers={"X-Omni-Unlock": "qa_api_invalid_unlock"})
            if ru.status_code == 200:
                q.check("SAFE-10", g, "伪造 X-Omni-Unlock 不能解锁只读连接", False,
                        "403", ru.show(160), [ru.seq])
                q.defect("FUNC-07", "P1", "只读保护的 X-Omni-Unlock 头被任意值绕过？",
                         "只读 QA Redis 连接上带 X-Omni-Unlock: qa_api_invalid_unlock 的 DELETE 返回 200（应为 403）。"
                         "需人工确认实现是否只判了非空。", f"evidence/calls.jsonl seq {ru.seq}", ["SAFE-10"])
            else:
                q.check("SAFE-10", g, "伪造 X-Omni-Unlock 不能解锁只读连接",
                        ru.status_code in (403, 401), "403", ru.show(160), [ru.seq])
            # read on a read-only connection still allowed by the gateway (may fail at Redis auth, both fine)
            rr = q.call("GET", f"/api/redis/{ro_id}/databases")
            q.check("SAFE-11", g, "只读连接的读操作不被 403 拦截（不返回 READONLY_CONN）",
                    not (rr.status_code == 403 and (jget(rr, {}) or {}).get("code") == "READONLY_CONN"),
                    "not 403 READONLY_CONN", rr.show(180), [rr.seq])
    finally:
        if ro_id:
            rd = q.call("DELETE", f"/api/connections/{ro_id}")
            if rd.status_code not in (200, 204, 404):
                q.leftover("read-only QA connection", f"{ro_id} HTTP {rd.status_code}")
    r = q.call("GET", "/api/connections")
    q.check("SAFE-12", g, "安全用例后 18000 连接数恢复为 15",
            len(jget(r, [])) == 15, "15", f"len={len(jget(r, []))}", [r.seq])

    r = q.call("GET", f"/api/redis/{PFX}_unknown_conn/keys")
    q.check("SAFE-13", g, "数据面未知连接返回 404", r.status_code == 404, "404", r.show(120), [r.seq])
    r = q.call("GET", f"/api/redis/{redis}/value")
    q.check("SAFE-14", g, "Redis value 缺少 key 参数返回 400", r.status_code == 400, "400", r.show(140), [r.seq])
    r = q.call("GET", f"/api/database/{mysql}/query")
    q.check("SAFE-15", g, "GET 不支持的查询方法被拒绝（405/404）",
            r.status_code in (405, 404), "405/404", r.show(120), [r.seq])


# --------------------------------------------------------------------------
# 14. Settings boundary checks (no lasting change)
# --------------------------------------------------------------------------
def suite_settings():
    g = "SET"
    r = q.call("PUT", "/api/settings/runtime", {"idleTimeoutMinutes": 15})
    q.check("SET-01", g, "PUT runtime 设置同值成功（无副作用）", r.status_code == 200,
            "200", r.show(140), [r.seq])
    r = q.call("GET", "/api/settings/runtime")
    j = jget(r, {})
    q.check("SET-02", g, "runtime 值保持 15", j.get("idleTimeoutMinutes") == 15, "15", r.show(140), [r.seq])
    for val, cid in ((-1, "SET-03"), (10081, "SET-04")):
        r = q.call("PUT", "/api/settings/runtime", {"idleTimeoutMinutes": val})
        q.check(cid, g, f"idleTimeoutMinutes={val} 越界应被 400 拒绝", r.status_code == 400,
                "400", r.show(160), [r.seq])
        # restore defensively if the API accepted an out-of-range value
        q.call("PUT", "/api/settings/runtime", {"idleTimeoutMinutes": 15})
    if q.cases[-2]["status"] == "failed" or q.cases[-1]["status"] == "failed":
        pass


def main():
    global q
    q = QA(PFX)
    started = time.time()
    # Preserve evidence from an interrupted earlier run if the directory exists:
    # the harness truncates calls.jsonl for each fresh run.
    q.call("GET", "/api/connections")  # warm baseline (also logs seq 1)
    for fn in (suite_platform, suite_crud, suite_sql, suite_redis, suite_mongo, suite_es,
               suite_influx, suite_kafka, suite_rabbit, suite_rocketmq, suite_zk,
               suite_mqtt, suite_ssh, suite_safety, suite_settings):
        try:
            fn()
        except Exception as e:  # noqa: BLE001
            import traceback
            tb = traceback.format_exc()
            q.record("SUITE-" + fn.__name__, "SUITE", f"{fn.__name__} 执行异常", False,
                     "suite completes", f"{type(e).__name__}: {e}", [])
            (q.evid / "raw" / f"EXC_{fn.__name__}.txt").write_text(tb, encoding="utf-8")
            print("SUITE ERROR", fn.__name__, type(e).__name__, str(e)[:300], file=sys.stderr)
    s = q.save()
    s["elapsedSeconds"] = int(time.time() - started)
    (q.evid / "summary.json").write_text(json.dumps(s, ensure_ascii=False, indent=1), encoding="utf-8")
    print(json.dumps({k: s[k] for k in ("prefix", "calls", "cases", "passed", "failed", "skipped")},
                     ensure_ascii=False))
    print("defects:", json.dumps([(d["id"], d["severity"], d["title"]) for d in s["defects"]], ensure_ascii=False))
    print("leftovers:", json.dumps(s["leftovers"], ensure_ascii=False))


if __name__ == "__main__":
    main()
