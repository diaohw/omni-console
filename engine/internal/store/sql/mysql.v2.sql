-- ============================================================
-- Omni Console 元数据库结构（MySQL 规范版 v2）
--
-- 与 PostgreSQL v2 保持表/列命名一致，类型按 MySQL 约定：
--   雪花 ID      -> BIGINT UNSIGNED（应用层生成）
--   TIMESTAMPTZ  -> DATETIME(3)（UTC 存储）
--   BOOLEAN      -> TINYINT(1)
--   JSONB        -> JSON
--   TEXT[]       -> JSON
--   COMMENT ON   -> 内联 COMMENT（MySQL 唯一支持方式）
--
-- 本文件尚未接管运行时（Load() 仍读取 mysql.sql）。
-- ============================================================

SET NAMES utf8mb4;

-- ---------- 连接分组 ----------
CREATE TABLE IF NOT EXISTS connection_group (
    id          BIGINT UNSIGNED NOT NULL COMMENT '主键，雪花 ID（应用层生成）',
    parent_id   BIGINT UNSIGNED NULL     COMMENT '父分组 ID，NULL 表示根节点；删父级联删子',
    name        VARCHAR(64)     NOT NULL COMMENT '分组名称，同层唯一',
    sort_order  INT             NOT NULL DEFAULT 0 COMMENT '同级排序值，升序',
    created_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '创建时间',
    updated_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_group_parent_name (parent_id, name),
    KEY idx_group_parent (parent_id),
    CONSTRAINT fk_group_parent FOREIGN KEY (parent_id) REFERENCES connection_group (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci
  COMMENT = '连接分组：左侧树的文件夹层级';

-- ---------- 连接（单表，不按类型拆分）----------
CREATE TABLE IF NOT EXISTS connection (
    id            BIGINT UNSIGNED NOT NULL COMMENT '主键，雪花 ID（JSON 输出为字符串）',
    name          VARCHAR(128)    NOT NULL COMMENT '显示名称',
    category      VARCHAR(32)     NOT NULL COMMENT '大类：database / middleware / nosql',
    type          VARCHAR(32)     NOT NULL COMMENT '类型：mysql / postgresql / dm / redis / mongodb / es',
    host          VARCHAR(255)    NOT NULL DEFAULT '' COMMENT '主机地址',
    port          INT             NOT NULL DEFAULT 0  COMMENT '端口，0 表示该类型默认端口',
    username      VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '登录用户名（避开保留字 user）',
    password_enc  TEXT            NOT NULL COMMENT 'AES-GCM 加密后的密码',
    database_name VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '默认库名；Redis 为 db 序号；ES 为索引前缀',
    read_only     TINYINT(1)      NOT NULL DEFAULT 0  COMMENT '只读连接：1 拒绝一切写操作',
    group_id      BIGINT UNSIGNED NULL     COMMENT '所属分组；分组删除时置 NULL',
    params        JSON            NULL     COMMENT '类型专属参数：ssl / charset / authSource / sentinel 等',
    ssh           JSON            NULL     COMMENT 'SSH 隧道：host / port / user / pass；NULL 为直连',
    tags          JSON            NULL     COMMENT '标签数组，用于筛选',
    created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '创建时间',
    updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '更新时间',
    PRIMARY KEY (id),
    KEY idx_conn_group (group_id),
    KEY idx_conn_category (category),
    KEY idx_conn_type (type),
    CONSTRAINT fk_conn_group FOREIGN KEY (group_id) REFERENCES connection_group (id) ON DELETE SET NULL,
    CONSTRAINT ck_conn_category CHECK (category IN ('database', 'middleware', 'nosql')),
    CONSTRAINT ck_conn_port CHECK (port BETWEEN 0 AND 65535)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci
  COMMENT = '连接配置：左侧树的数据源（数据库 / 中间件 / NoSQL）';

-- ---------- 登录用户（避开保留字 user）----------
CREATE TABLE IF NOT EXISTS app_user (
    id            BIGINT UNSIGNED NOT NULL COMMENT '主键，雪花 ID',
    username      VARCHAR(64)     NOT NULL COMMENT '登录名，全局唯一',
    password_hash VARCHAR(255)    NOT NULL COMMENT 'bcrypt 哈希',
    role          VARCHAR(16)     NOT NULL DEFAULT 'user' COMMENT '角色：admin / user',
    created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '创建时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_user_username (username),
    CONSTRAINT ck_user_role CHECK (role IN ('admin', 'user'))
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci
  COMMENT = '登录用户（cluster 模式启用鉴权时使用）';

-- ---------- 审计 ----------
CREATE TABLE IF NOT EXISTS audit (
    id     BIGINT UNSIGNED NOT NULL COMMENT '主键，雪花 ID',
    ts     DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '发生时间',
    actor  VARCHAR(128)    NOT NULL DEFAULT 'local' COMMENT '操作者',
    action VARCHAR(32)     NOT NULL COMMENT '动作：login / login_failed / logout / ddl / export',
    target VARCHAR(255)    NOT NULL DEFAULT '' COMMENT '目标对象：连接名或 库.表',
    detail TEXT            NOT NULL COMMENT '详情：DDL 存完整 SQL，登录存用户名',
    ok     TINYINT(1)      NOT NULL DEFAULT 1 COMMENT '是否成功',
    PRIMARY KEY (id),
    KEY idx_audit_ts (ts),
    KEY idx_audit_action (action),
    KEY idx_audit_actor (actor)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci
  COMMENT = '操作审计日志：登录、DDL 等动作留痕';

-- ---------- DDL 变更历史 ----------
CREATE TABLE IF NOT EXISTS ddl_history (
    id            BIGINT UNSIGNED NOT NULL COMMENT '主键，雪花 ID',
    ts            DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '变更时间',
    actor         VARCHAR(128)    NOT NULL DEFAULT 'local' COMMENT '操作者',
    conn_id       BIGINT UNSIGNED NULL COMMENT '连接 ID；连接删除时置 NULL',
    conn_name     VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '当时的连接名快照',
    database_name VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '目标库名',
    schema_name   VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '模式名（MySQL 为库名）',
    table_name    VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '表名',
    action        VARCHAR(16)     NOT NULL COMMENT '动作：create / alter',
    db_type       VARCHAR(32)     NOT NULL DEFAULT '' COMMENT '数据库类型',
    status        VARCHAR(16)     NOT NULL DEFAULT 'ok' COMMENT '结果：ok / failed',
    message       TEXT            NOT NULL COMMENT '失败原因，成功为空',
    before_def    JSON            NULL COMMENT '变更前结构快照',
    after_def     JSON            NULL COMMENT '变更后结构快照（仅成功）',
    statements    TEXT            NOT NULL COMMENT '实际执行的 SQL',
    duration_ms   INT             NOT NULL DEFAULT 0 COMMENT '耗时（毫秒）',
    PRIMARY KEY (id),
    KEY idx_ddl_target (conn_id, database_name, schema_name, table_name, ts),
    KEY idx_ddl_status (status),
    KEY idx_ddl_ts (ts),
    CONSTRAINT fk_ddl_conn FOREIGN KEY (conn_id) REFERENCES connection (id) ON DELETE SET NULL,
    CONSTRAINT ck_ddl_action CHECK (action IN ('create', 'alter')),
    CONSTRAINT ck_ddl_status CHECK (status IN ('ok', 'failed'))
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci
  COMMENT = '表结构变更历史：记录变更前后快照与实际执行的 SQL';
