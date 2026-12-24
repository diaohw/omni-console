-- +goose Up
-- ============================================================
-- Omni Console 元数据库结构（MySQL）
-- 由 engine/internal/store/sql 通过 go:embed 加载
--
-- 约束：
--   1. 只放 CREATE TABLE / CREATE INDEX，必须幂等（IF NOT EXISTS）
--   2. 列变更（老库补列）请放在 Go 的 migrate 里执行，避免方言差异
--   3. 所有语句用分号结尾，按顺序执行
-- ============================================================

CREATE TABLE IF NOT EXISTS connection (
    id            VARCHAR(191) PRIMARY KEY,
    name          VARCHAR(255) NOT NULL,
    category      VARCHAR(64)  NOT NULL DEFAULT '',
    type          VARCHAR(32)  NOT NULL,
    host          VARCHAR(255) NOT NULL,
    port          INTEGER      NOT NULL,
    `user`        VARCHAR(128) NOT NULL,
    password_enc  VARCHAR(255) NOT NULL DEFAULT '',
    `database`    VARCHAR(128) NOT NULL DEFAULT '',
    group_id      VARCHAR(191) NOT NULL DEFAULT '',
    group_name    VARCHAR(128) NOT NULL DEFAULT '',
    tags_json     TEXT,
    extra_json    TEXT,
    ssh_host      VARCHAR(255) NOT NULL DEFAULT '',
    ssh_port      INTEGER      NOT NULL DEFAULT 0,
    ssh_user      VARCHAR(128) NOT NULL DEFAULT '',
    ssh_pass      VARCHAR(255) NOT NULL DEFAULT '',
    ssl_json      TEXT,
    read_only     INTEGER      NOT NULL DEFAULT 0,
    created_at    VARCHAR(40)  NOT NULL,
    updated_at    VARCHAR(40)  NOT NULL
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `user` (
    id            VARCHAR(191) PRIMARY KEY,
    username      VARCHAR(191) UNIQUE NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    role          VARCHAR(32)  NOT NULL DEFAULT 'user',
    created_at    BIGINT NOT NULL
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS audit (
    id     BIGINT AUTO_INCREMENT PRIMARY KEY,
    `time` BIGINT NOT NULL,
    `user` VARCHAR(128) NOT NULL,
    action VARCHAR(32) NOT NULL,
    detail TEXT
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS ddl_history (
    id             BIGINT AUTO_INCREMENT PRIMARY KEY,
    ts             BIGINT NOT NULL DEFAULT 0,
    `user`         VARCHAR(128) NOT NULL DEFAULT '',
    conn_id        VARCHAR(191) NOT NULL DEFAULT '',
    conn_name      VARCHAR(255) NOT NULL DEFAULT '',
    database_name  VARCHAR(128) NOT NULL DEFAULT '',
    schema_name    VARCHAR(128) NOT NULL DEFAULT '',
    table_name     VARCHAR(128) NOT NULL DEFAULT '',
    action         VARCHAR(32)  NOT NULL DEFAULT 'alter',
    db_type        VARCHAR(32)  NOT NULL DEFAULT '',
    before_json    LONGTEXT,
    after_json     LONGTEXT,
    statements     LONGTEXT,
    result         VARCHAR(64)  NOT NULL DEFAULT '',
    duration_ms    BIGINT NOT NULL DEFAULT 0,
    KEY idx_ddl_history_target (conn_id, schema_name, table_name, ts)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS db_connection (
    connection_id     VARCHAR(191) PRIMARY KEY,
    db_type           VARCHAR(32)  NOT NULL DEFAULT '',
    host              VARCHAR(255) NOT NULL DEFAULT '',
    port              INTEGER      NOT NULL DEFAULT 0,
    `user`            VARCHAR(128) NOT NULL DEFAULT '',
    password_enc      VARCHAR(255) NOT NULL DEFAULT '',
    `database`        VARCHAR(128) NOT NULL DEFAULT '',
    remember_password INTEGER      NOT NULL DEFAULT 0,
    read_only         INTEGER      NOT NULL DEFAULT 0,
    ssl_json          TEXT,
    http_json         TEXT,
    advanced_json     TEXT,
    created_at        VARCHAR(40)  NOT NULL DEFAULT '',
    updated_at        VARCHAR(40)  NOT NULL
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS connection_group (
    id         VARCHAR(191) PRIMARY KEY,
    parent_id  VARCHAR(191) NOT NULL DEFAULT '',
    name       VARCHAR(128) NOT NULL,
    sort_order INTEGER      NOT NULL DEFAULT 0,
    created_at VARCHAR(40)  NOT NULL,
    updated_at VARCHAR(40)  NOT NULL,
    UNIQUE(parent_id, name)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

-- ---------- ER 图布局（一张图 = 连接 + 模式）----------
CREATE TABLE IF NOT EXISTS er_layout (
    conn_id     VARCHAR(191)  NOT NULL COMMENT '连接 ID',
    schema_name VARCHAR(128)  NOT NULL DEFAULT '' COMMENT '模式名，MySQL 为空串',
    layout_json LONGTEXT      NOT NULL COMMENT '布局 JSON：pos / scale / offset',
    updated_at  VARCHAR(40)   NOT NULL DEFAULT '' COMMENT '最后保存时间',
    PRIMARY KEY (conn_id, schema_name)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COMMENT = 'ER 图布局';

-- ---------- 用户偏好（按用户保存的界面/行为偏好）----------
CREATE TABLE IF NOT EXISTS user_pref (
    user_id    VARCHAR(128) NOT NULL COMMENT '账号名；单机/桌面模式固定为 local',
    `key`      VARCHAR(128) NOT NULL COMMENT '偏好键，如 theme.mode',
    `value`    LONGTEXT     NOT NULL COMMENT '偏好值（JSON 编码后的文本）',
    updated_at BIGINT       NOT NULL DEFAULT 0 COMMENT '最后写入时间（unix 秒）',
    PRIMARY KEY (user_id, `key`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COMMENT = '用户偏好';

CREATE TABLE IF NOT EXISTS session (
    token      VARCHAR(191) PRIMARY KEY COMMENT '会话 token',
    username   VARCHAR(128) NOT NULL     COMMENT '所属账号',
    created_at BIGINT       NOT NULL     COMMENT '创建时间（unix 秒）',
    expires_at BIGINT       NOT NULL     COMMENT '过期时间（unix 秒）',
    last_seen  BIGINT       NOT NULL DEFAULT 0 COMMENT '最近使用时间（unix 秒）',
    INDEX idx_session_expires (expires_at),
    INDEX idx_session_user (username)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COMMENT = '登录会话';

-- ---------- 写入安全网关令牌（只读解锁 / 二次确认挑战 / 一次性确认）----------
CREATE TABLE IF NOT EXISTS safety_token (
    kind        VARCHAR(32)  NOT NULL,
    token       VARCHAR(191) NOT NULL,
    conn_id     VARCHAR(191) NOT NULL DEFAULT '',
    action      VARCHAR(64)  NOT NULL DEFAULT '',
    fingerprint VARCHAR(128) NOT NULL DEFAULT '',
    risk        VARCHAR(16)  NOT NULL DEFAULT '',
    reason      VARCHAR(255) NOT NULL DEFAULT '',
    expires_at  BIGINT       NOT NULL,
    PRIMARY KEY (kind, token),
    INDEX idx_safety_token_conn (conn_id, kind),
    INDEX idx_safety_token_expires (expires_at)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COMMENT = '写入安全网关令牌';

-- +goose Down
-- v1.0 是初始结构，不支持回滚（回滚等于删库）
SELECT 1;
