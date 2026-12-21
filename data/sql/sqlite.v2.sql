-- ============================================================
-- Omni Console 元数据库结构（SQLite 规范版 v2）
--
-- 与 PostgreSQL v2 保持一致的表/列命名，仅做类型降级：
--   雪花 ID      -> INTEGER（同样由应用层生成）
--   TIMESTAMPTZ  -> TEXT（RFC3339，UTC）
--   BOOLEAN      -> INTEGER（0/1）
--   JSONB        -> TEXT（JSON 字符串）
--   TEXT[]       -> TEXT（JSON 数组）
--
-- SQLite 不支持 COMMENT ON，说明以 -- 注释形式保留。
-- 本文件尚未接管运行时（Load() 仍读取 sqlite.sql）。
-- ============================================================

-- ---------- 连接分组 ----------
CREATE TABLE IF NOT EXISTS connection_group (
    id          INTEGER PRIMARY KEY,                     -- 雪花 ID
    parent_id   INTEGER REFERENCES connection_group(id) ON DELETE CASCADE,
    name        TEXT    NOT NULL,                        -- 分组名，同层唯一
    sort_order  INTEGER NOT NULL DEFAULT 0,              -- 同级排序
    created_at  TEXT    NOT NULL DEFAULT '',             -- RFC3339
    updated_at  TEXT    NOT NULL DEFAULT '',
    UNIQUE (parent_id, name)
);
CREATE INDEX IF NOT EXISTS idx_group_parent ON connection_group(parent_id);

-- ---------- 连接（单表，不按类型拆分）----------
CREATE TABLE IF NOT EXISTS connection (
    id            INTEGER PRIMARY KEY,                   -- 雪花 ID
    name          TEXT    NOT NULL,
    category      TEXT    NOT NULL,                      -- database / middleware / nosql
    type          TEXT    NOT NULL,                      -- mysql / postgresql / dm / redis / mongodb / es
    host          TEXT    NOT NULL DEFAULT '',
    port          INTEGER NOT NULL DEFAULT 0,
    username      TEXT    NOT NULL DEFAULT '',           -- 避开保留字 user
    password_enc  TEXT    NOT NULL DEFAULT '',
    database_name TEXT    NOT NULL DEFAULT '',
    read_only     INTEGER NOT NULL DEFAULT 0,            -- 0/1
    group_id      INTEGER REFERENCES connection_group(id) ON DELETE SET NULL,
    params        TEXT    NOT NULL DEFAULT '{}',         -- 类型专属参数（JSON）
    ssh           TEXT,                                  -- SSH 隧道（JSON），NULL 表示直连
    tags          TEXT    NOT NULL DEFAULT '[]',         -- 标签（JSON 数组）
    created_at    TEXT    NOT NULL DEFAULT '',
    updated_at    TEXT    NOT NULL DEFAULT '',
    CHECK (category IN ('database', 'middleware', 'nosql')),
    CHECK (port BETWEEN 0 AND 65535)
);
CREATE INDEX IF NOT EXISTS idx_conn_group    ON connection(group_id);
CREATE INDEX IF NOT EXISTS idx_conn_category ON connection(category);
CREATE INDEX IF NOT EXISTS idx_conn_type     ON connection(type);

-- ---------- 登录用户（避开保留字 user）----------
CREATE TABLE IF NOT EXISTS app_user (
    id            INTEGER PRIMARY KEY,                   -- 雪花 ID
    username      TEXT    NOT NULL UNIQUE,               -- 登录名
    password_hash TEXT    NOT NULL,                      -- bcrypt
    role          TEXT    NOT NULL DEFAULT 'user',       -- admin / user
    created_at    TEXT    NOT NULL DEFAULT '',
    CHECK (role IN ('admin', 'user'))
);

-- ---------- 审计 ----------
CREATE TABLE IF NOT EXISTS audit (
    id     INTEGER PRIMARY KEY,                          -- 雪花 ID
    ts     TEXT    NOT NULL DEFAULT '',                  -- RFC3339
    actor  TEXT    NOT NULL DEFAULT 'local',
    action TEXT    NOT NULL,                             -- login / ddl / export
    target TEXT    NOT NULL DEFAULT '',
    detail TEXT    NOT NULL DEFAULT '',
    ok     INTEGER NOT NULL DEFAULT 1                    -- 0/1
);
CREATE INDEX IF NOT EXISTS idx_audit_ts     ON audit(ts DESC);
CREATE INDEX IF NOT EXISTS idx_audit_action ON audit(action);
CREATE INDEX IF NOT EXISTS idx_audit_actor  ON audit(actor);

-- ---------- DDL 变更历史 ----------
CREATE TABLE IF NOT EXISTS ddl_history (
    id            INTEGER PRIMARY KEY,                   -- 雪花 ID
    ts            TEXT    NOT NULL DEFAULT '',           -- RFC3339
    actor         TEXT    NOT NULL DEFAULT 'local',
    conn_id       INTEGER REFERENCES connection(id) ON DELETE SET NULL,
    conn_name     TEXT    NOT NULL DEFAULT '',
    database_name TEXT    NOT NULL DEFAULT '',
    schema_name   TEXT    NOT NULL DEFAULT '',
    table_name    TEXT    NOT NULL DEFAULT '',
    action        TEXT    NOT NULL,                      -- create / alter
    db_type       TEXT    NOT NULL DEFAULT '',
    status        TEXT    NOT NULL DEFAULT 'ok',         -- ok / failed
    message       TEXT    NOT NULL DEFAULT '',           -- 失败原因
    before_def    TEXT,                                  -- 变更前结构快照（JSON）
    after_def     TEXT,                                  -- 变更后结构快照（JSON）
    statements    TEXT    NOT NULL DEFAULT '',           -- 实际执行的 SQL
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    CHECK (action IN ('create', 'alter')),
    CHECK (status IN ('ok', 'failed'))
);
CREATE INDEX IF NOT EXISTS idx_ddl_target ON ddl_history
    (conn_id, database_name, schema_name, table_name, ts);
CREATE INDEX IF NOT EXISTS idx_ddl_status ON ddl_history(status);
CREATE INDEX IF NOT EXISTS idx_ddl_ts     ON ddl_history(ts);
