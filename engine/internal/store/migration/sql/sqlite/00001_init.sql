-- +goose Up
-- ============================================================
-- Omni Console 元数据库结构（SQLite）
-- 由 engine/internal/store/schema 通过 go:embed 加载
--
-- 约束：
--   1. 只放 CREATE TABLE / CREATE INDEX，必须幂等（IF NOT EXISTS）
--   2. 列变更（老库补列）请放在 Go 的 migrate 里执行，避免方言差异
--   3. 所有语句用分号结尾，按顺序执行
-- ============================================================

CREATE TABLE IF NOT EXISTS connection (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    category     TEXT NOT NULL DEFAULT '',
    type         TEXT NOT NULL,
    host         TEXT NOT NULL,
    port         INTEGER NOT NULL,
    user         TEXT NOT NULL,
    password_enc TEXT NOT NULL DEFAULT '',
    database     TEXT NOT NULL DEFAULT '',
    group_id     TEXT NOT NULL DEFAULT '',
    group_name   TEXT NOT NULL DEFAULT '',
    tags_json    TEXT NOT NULL DEFAULT '[]',
    extra_json   TEXT NOT NULL DEFAULT '{}',
    ssh_host     TEXT NOT NULL DEFAULT '',
    ssh_port     INTEGER NOT NULL DEFAULT 0,
    ssh_user     TEXT NOT NULL DEFAULT '',
    ssh_pass     TEXT NOT NULL DEFAULT '',
    ssl_json     TEXT NOT NULL DEFAULT '{}',
    read_only    INTEGER NOT NULL DEFAULT 0,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS user (
    id            TEXT PRIMARY KEY,
    username      TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'user',
    created_at    INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS audit (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    time   INTEGER NOT NULL,
    user   TEXT NOT NULL,
    action TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS ddl_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts          INTEGER NOT NULL DEFAULT 0,
    "user"      TEXT NOT NULL DEFAULT '',
    conn_id     TEXT NOT NULL DEFAULT '',
    conn_name   TEXT NOT NULL DEFAULT '',
    database_name TEXT NOT NULL DEFAULT '',
    schema_name TEXT NOT NULL DEFAULT '',
    table_name  TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL DEFAULT 'alter',
    db_type     TEXT NOT NULL DEFAULT '',
    before_json TEXT NOT NULL DEFAULT '',
    after_json  TEXT NOT NULL DEFAULT '',
    statements  TEXT NOT NULL DEFAULT '',
    result      TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_ddl_history_target ON ddl_history(conn_id, schema_name, table_name, ts);
CREATE TABLE IF NOT EXISTS db_connection (
    connection_id     TEXT PRIMARY KEY,
    db_type           TEXT NOT NULL DEFAULT '',
    host              TEXT NOT NULL DEFAULT '',
    port              INTEGER NOT NULL DEFAULT 0,
    user              TEXT NOT NULL DEFAULT '',
    password_enc      TEXT NOT NULL DEFAULT '',
    database          TEXT NOT NULL DEFAULT '',
    remember_password INTEGER NOT NULL DEFAULT 0,
    read_only         INTEGER NOT NULL DEFAULT 0,
    ssl_json          TEXT NOT NULL DEFAULT '{}',
    http_json         TEXT NOT NULL DEFAULT '{}',
    advanced_json     TEXT NOT NULL DEFAULT '{}',
    created_at        TEXT NOT NULL DEFAULT '',
    updated_at        TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS connection_group (
    id         TEXT PRIMARY KEY,
    parent_id  TEXT NOT NULL DEFAULT '',
    name       TEXT NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(parent_id, name)
);

-- ---------- ER 图布局（一张图 = 连接 + 模式）----------
CREATE TABLE IF NOT EXISTS er_layout (
    conn_id     TEXT NOT NULL,
    schema_name TEXT NOT NULL DEFAULT '',
    layout_json TEXT NOT NULL DEFAULT '{}',
    updated_at  TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (conn_id, schema_name)
);

-- ---------- 用户偏好（按用户保存的界面/行为偏好）----------
CREATE TABLE IF NOT EXISTS user_pref (
    user_id    TEXT NOT NULL,
    key        TEXT NOT NULL,
    value      TEXT NOT NULL DEFAULT '',
    updated_at BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, key)
);

-- ---------- 登录会话（持久化；进程/容器重启后仍保持登录）----------
CREATE TABLE IF NOT EXISTS session (
    token      TEXT PRIMARY KEY,
    username   TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_session_expires ON session(expires_at);
CREATE INDEX IF NOT EXISTS idx_session_user    ON session(username);

-- ---------- 写入安全网关令牌（只读解锁 / 二次确认挑战 / 一次性确认）----------
CREATE TABLE IF NOT EXISTS safety_token (
    kind        TEXT NOT NULL,
    token       TEXT NOT NULL,
    conn_id     TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL DEFAULT '',
    fingerprint TEXT NOT NULL DEFAULT '',
    risk        TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT '',
    expires_at  INTEGER NOT NULL,
    PRIMARY KEY (kind, token)
);
CREATE INDEX IF NOT EXISTS idx_safety_token_conn    ON safety_token(conn_id, kind);
CREATE INDEX IF NOT EXISTS idx_safety_token_expires ON safety_token(expires_at);

-- +goose Down
-- v1.0 是初始结构，不支持回滚（回滚等于删库）
SELECT 1;
