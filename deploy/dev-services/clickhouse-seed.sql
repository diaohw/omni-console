-- Omni Console ClickHouse 联调种子数据
-- 用法：docker exec -i omni-clickhouse clickhouse-client --multiquery < clickhouse-seed.sql
-- 目标：给「结构树 / SQL IDE / 结果集」提供有类型的表、有量的行，方便验证分页与列类型展示

CREATE DATABASE IF NOT EXISTS omni_demo;

DROP TABLE IF EXISTS omni_demo.events;
CREATE TABLE omni_demo.events
(
    event_time DateTime,
    level      LowCardinality(String),
    service    LowCardinality(String),
    message    String,
    latency_ms UInt32,
    tags       Array(String)
)
ENGINE = MergeTree
PARTITION BY toYYYYMMDD(event_time)
ORDER BY (event_time, service);

INSERT INTO omni_demo.events
SELECT
    now() - toIntervalMinute(number)                       AS event_time,
    ['info', 'warn', 'error'][1 + number % 3]              AS level,
    ['api', 'worker', 'scheduler'][1 + number % 3]         AS service,
    concat('demo event #', toString(number))               AS message,
    toUInt32(20 + number % 480)                            AS latency_ms,
    ['demo', concat('shard-', toString(number % 4))]       AS tags
FROM numbers(120);

DROP TABLE IF EXISTS omni_demo.orders;
CREATE TABLE omni_demo.orders
(
    order_id   UInt64,
    user_id    UInt32,
    amount     Decimal(12, 2),
    status     LowCardinality(String),
    created_at DateTime,
    remark     Nullable(String)
)
ENGINE = MergeTree
ORDER BY (created_at, order_id);

INSERT INTO omni_demo.orders
SELECT
    toUInt64(100000 + number)                              AS order_id,
    toUInt32(1 + number % 20)                              AS user_id,
    toDecimal64(19.9 + number * 3.5, 2)                    AS amount,
    ['PAID', 'PENDING', 'REFUNDED'][1 + number % 3]        AS status,
    now() - toIntervalHour(number)                         AS created_at,
    if(number % 5 = 0, NULL, concat('note-', toString(number))) AS remark
FROM numbers(60);

-- 便于验证「大表读取」和分页的宽表
DROP TABLE IF EXISTS omni_demo.wide_metrics;
CREATE TABLE omni_demo.wide_metrics
(
    ts        DateTime,
    host      LowCardinality(String),
    cpu       Float32,
    mem       Float32,
    disk_io   Float32,
    net_in    Float32,
    net_out   Float32
)
ENGINE = MergeTree
ORDER BY ts;

INSERT INTO omni_demo.wide_metrics
SELECT
    now() - toIntervalSecond(number * 30)          AS ts,
    concat('node-', toString(number % 5))          AS host,
    toFloat32(10 + number % 70)                    AS cpu,
    toFloat32(30 + number % 50)                    AS mem,
    toFloat32(number % 100)                        AS disk_io,
    toFloat32(number % 200)                        AS net_in,
    toFloat32(number % 150)                        AS net_out
FROM numbers(500);
