-- ClickHouse 演示数据：3 个业务库 / 9 张表 + 1 视图，覆盖常见引擎
-- 用法（容器内）：docker exec -i omni-clickhouse clickhouse-client --user omni --password omni123 --multiquery < clickhouse-demo.sql
-- 账号：omni / omni123；HTTP http://127.0.0.1:8123，native TCP 127.0.0.1:19000

------------------------------------------------------------------
-- 1) omni_analytics：行为分析（MergeTree 分区 + SummingMergeTree 预聚合 + 视图）
------------------------------------------------------------------
CREATE DATABASE IF NOT EXISTS omni_analytics;

DROP TABLE IF EXISTS omni_analytics.page_views;
CREATE TABLE omni_analytics.page_views
(
    event_time  DateTime,
    user_id     UInt32,
    page        LowCardinality(String),
    device      LowCardinality(String),
    country     LowCardinality(String),
    duration_ms UInt32
)
ENGINE = MergeTree
PARTITION BY toYYYYMMDD(event_time)
ORDER BY (page, event_time);

INSERT INTO omni_analytics.page_views
SELECT
    now() - toIntervalSecond(rand() % 604800)        AS event_time,
    (rand() % 5000) + 1                              AS user_id,
    ['/home', '/search', '/product', '/cart', '/checkout', '/help', '/blog'][(rand() % 7) + 1] AS page,
    ['desktop', 'mobile', 'tablet'][(rand() % 3) + 1] AS device,
    ['CN', 'US', 'JP', 'DE', 'SG'][(rand() % 5) + 1]  AS country,
    (rand() % 60000) + 300                           AS duration_ms
FROM numbers(20000);

DROP TABLE IF EXISTS omni_analytics.sessions;
CREATE TABLE omni_analytics.sessions
(
    session_id String,
    user_id    UInt32,
    started_at DateTime,
    ended_at   Nullable(DateTime),
    country    LowCardinality(String),
    pages      UInt16,
    revenue    Nullable(Decimal(10, 2)),
    device     LowCardinality(String)
)
ENGINE = ReplacingMergeTree
ORDER BY session_id;

INSERT INTO omni_analytics.sessions
SELECT
    session_id,
    user_id,
    started_at,
    if(n % 12 = 0, NULL, started_at + toIntervalSecond((rand() % 3600) + 60)) AS ended_at,
    country,
    toUInt16((rand() % 20) + 1)                                               AS pages,
    if(n % 3 = 0, NULL, toDecimal64((rand() % 50000) / 100, 2))               AS revenue,
    device
FROM
(
    SELECT
        number                                             AS n,
        concat('s-', toString(number))                     AS session_id,
        (rand() % 5000) + 1                                AS user_id,
        now() - toIntervalSecond(rand() % 604800)          AS started_at,
        ['CN', 'US', 'JP', 'DE', 'SG'][(rand() % 5) + 1]   AS country,
        ['desktop', 'mobile', 'tablet'][(rand() % 3) + 1]  AS device
    FROM numbers(5000)
);

DROP TABLE IF EXISTS omni_analytics.daily_rollup;
CREATE TABLE omni_analytics.daily_rollup
(
    day   Date,
    page  LowCardinality(String),
    views UInt64,
    users UInt64
)
ENGINE = SummingMergeTree
ORDER BY (day, page);

INSERT INTO omni_analytics.daily_rollup
SELECT
    toDate(event_time) AS day,
    page,
    count()            AS views,
    uniqExact(user_id) AS users
FROM omni_analytics.page_views
GROUP BY day, page;

CREATE OR REPLACE VIEW omni_analytics.v_top_pages AS
SELECT page, count() AS views, round(avg(duration_ms)) AS avg_ms
FROM omni_analytics.page_views
GROUP BY page
ORDER BY views DESC
LIMIT 10;

------------------------------------------------------------------
-- 2) omni_ops：运维监控（按月分区 + Enum 级别 + 任务流水）
------------------------------------------------------------------
CREATE DATABASE IF NOT EXISTS omni_ops;

DROP TABLE IF EXISTS omni_ops.host_metrics;
CREATE TABLE omni_ops.host_metrics
(
    ts     DateTime,
    host   LowCardinality(String),
    cpu    Float32,
    mem    Float32,
    disk   Float32,
    net_in UInt64
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (host, ts);

INSERT INTO omni_ops.host_metrics
SELECT
    now() - toIntervalSecond(number * 60)               AS ts,
    concat('node-', toString((number % 5) + 1))          AS host,
    round(randCanonical() * 100, 2)                     AS cpu,
    round(randCanonical() * 100, 2)                     AS mem,
    round(randCanonical() * 100, 2)                     AS disk,
    rand() % 1000000                                    AS net_in
FROM numbers(30000);

DROP TABLE IF EXISTS omni_ops.alerts;
CREATE TABLE omni_ops.alerts
(
    ts      DateTime,
    level   Enum8('info' = 1, 'warn' = 2, 'error' = 3),
    service LowCardinality(String),
    message String,
    acked   UInt8
)
ENGINE = MergeTree
ORDER BY (ts, level);

INSERT INTO omni_ops.alerts
SELECT
    now() - toIntervalSecond(rand() % 259200) AS ts,
    ['info', 'warn', 'error'][(rand() % 3) + 1] AS level,
    ['engine', 'frontend', 'kafka', 'rocketmq', 'rabbitmq', 'mongodb', 'redis'][(rand() % 7) + 1] AS service,
    ['连接超时', '磁盘使用率超过 85%', '消费堆积超过阈值', '节点心跳丢失', '慢查询数量上升', '证书即将过期'][(rand() % 6) + 1] AS message,
    rand() % 2 AS acked
FROM numbers(500);

DROP TABLE IF EXISTS omni_ops.job_runs;
CREATE TABLE omni_ops.job_runs
(
    job          LowCardinality(String),
    started_at   DateTime,
    duration_s   UInt32,
    status       LowCardinality(String),
    rows_written UInt64
)
ENGINE = MergeTree
ORDER BY (job, started_at);

INSERT INTO omni_ops.job_runs
SELECT
    ['etl_orders', 'etl_events', 'sync_users', 'backup_meta', 'rotate_logs'][(rand() % 5) + 1] AS job,
    now() - toIntervalSecond(rand() % 1209600) AS started_at,
    (rand() % 900) + 5                         AS duration_s,
    ['success', 'success', 'success', 'failed', 'running'][(rand() % 5) + 1] AS status,
    rand() % 500000                             AS rows_written
FROM numbers(3000);

------------------------------------------------------------------
-- 3) omni_shop：电商（Decimal 金额 + 数组列 + ReplacingMergeTree 商品）
------------------------------------------------------------------
CREATE DATABASE IF NOT EXISTS omni_shop;

DROP TABLE IF EXISTS omni_shop.customers;
CREATE TABLE omni_shop.customers
(
    id         UInt32,
    name       String,
    city       LowCardinality(String),
    created_at Date,
    vip        UInt8,
    tags       Array(String)
)
ENGINE = MergeTree
ORDER BY id;

INSERT INTO omni_shop.customers
SELECT
    toUInt32(number + 1)                                AS id,
    concat('user-', toString(number + 1))               AS name,
    ['北京', '上海', '深圳', '杭州', '成都', '广州'][(rand() % 6) + 1] AS city,
    toDate('2024-01-01') + (rand() % 700)               AS created_at,
    rand() % 2                                          AS vip,
    arrayMap(i -> ['新客', '复购', '高价值', '流失风险'][(rand() % 4) + 1], range(1, (rand() % 3) + 2)) AS tags
FROM numbers(2000);

DROP TABLE IF EXISTS omni_shop.products;
CREATE TABLE omni_shop.products
(
    sku        String,
    title      String,
    price      Decimal(10, 2),
    stock      Int32,
    updated_at DateTime
)
ENGINE = ReplacingMergeTree(updated_at)
ORDER BY sku;

INSERT INTO omni_shop.products
SELECT
    concat('SKU-', leftPad(toString(number + 1), 4, '0')) AS sku,
    concat('商品-', toString(number + 1))                  AS title,
    toDecimal64((rand() % 100000) / 100, 2)                AS price,
    toInt32(rand() % 500)                                  AS stock,
    now() - toIntervalDay(rand() % 90)                     AS updated_at
FROM numbers(200);

DROP TABLE IF EXISTS omni_shop.orders;
CREATE TABLE omni_shop.orders
(
    order_id    String,
    customer_id UInt32,
    amount      Decimal(12, 2),
    status      LowCardinality(String),
    ordered_at  DateTime,
    items       Array(String)
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(ordered_at)
ORDER BY (status, ordered_at);

INSERT INTO omni_shop.orders
SELECT
    concat('ORD-', leftPad(toString(number + 1), 6, '0'))            AS order_id,
    toUInt32((rand() % 2000) + 1)                                     AS customer_id,
    toDecimal64((rand() % 200000) / 100, 2)                           AS amount,
    ['PAID', 'PAID', 'PAID', 'PENDING', 'REFUNDED', 'CANCELLED'][(rand() % 6) + 1] AS status,
    now() - toIntervalDay(rand() % 120)                               AS ordered_at,
    arrayMap(i -> concat('SKU-', leftPad(toString((rand() % 200) + 1), 4, '0')), range(1, (rand() % 4) + 2)) AS items
FROM numbers(8000);

------------------------------------------------------------------
-- 汇总校验
------------------------------------------------------------------
SELECT database, table, sum(rows) AS rows, formatReadableSize(sum(bytes_on_disk)) AS size
FROM system.parts
WHERE active AND database IN ('omni_analytics', 'omni_ops', 'omni_shop')
GROUP BY database, table
ORDER BY database, table;
