-- ============================================================
-- Omni Console 元数据库结构（MySQL（预留，元数据库暂未启用））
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
    id     BIGINT AUTO_INCREMENT PRIMARY KEY,
    time   INTEGER NOT NULL,
    user   TEXT NOT NULL,
    action TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS ddl_history (
    id          BIGINT AUTO_INCREMENT PRIMARY KEY,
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
    conn_id     VARCHAR(64)  NOT NULL COMMENT '连接 ID',
    schema_name VARCHAR(128) NOT NULL DEFAULT '' COMMENT '模式名，MySQL 为空串',
    layout_json LONGTEXT     NOT NULL COMMENT '布局 JSON：pos / scale / offset',
    updated_at  VARCHAR(40)  NOT NULL DEFAULT '' COMMENT '最后保存时间',
    PRIMARY KEY (conn_id, schema_name)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci
  COMMENT = 'ER 图布局';

-- ---------- 用户偏好（按用户保存的界面/行为偏好）----------
CREATE TABLE IF NOT EXISTS user_pref (
    user_id    VARCHAR(128) NOT NULL COMMENT '账号名；单机/桌面模式固定为 local',
    `key`      VARCHAR(128) NOT NULL COMMENT '偏好键，如 theme.mode',
    value      LONGTEXT     NOT NULL COMMENT '偏好值（JSON 编码后的文本）',
    updated_at BIGINT       NOT NULL DEFAULT 0 COMMENT '最后写入时间（unix 秒）',
    PRIMARY KEY (user_id, `key`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci
  COMMENT = '用户偏好';
