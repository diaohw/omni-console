-- ============================================================
-- Omni Console 元数据库结构（PostgreSQL 规范版 v2）
--
-- 设计要点：
--   1. 主键统一雪花 ID（BIGINT，应用层生成；JSON 输出为字符串防 JS 精度丢失）
--   2. connection 单表设计，类型专属参数放 params JSONB，不按类型拆表
--   3. 时间统一 TIMESTAMPTZ，布尔统一 BOOLEAN，JSON 统一 JSONB
--   4. 建立外键（分组 / 连接 / DDL 历史）并明确级联策略
--   5. 全部表与字段带 COMMENT ON 说明
--
-- 迁移说明：
--   本文件为 v2 结构，尚未接管运行时（Load() 仍读取 postgres.sql）。
--   切换时需要同步改造 store 层的读写列名与 ID 生成方式。
-- ============================================================

-- ---------- 连接分组 ----------
CREATE TABLE IF NOT EXISTS connection_group (
    id          BIGINT      PRIMARY KEY,
    parent_id   BIGINT      REFERENCES connection_group(id) ON DELETE CASCADE,
    name        VARCHAR(64) NOT NULL,
    sort_order  INT         NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT uk_group_parent_name UNIQUE (parent_id, name)
);
CREATE INDEX IF NOT EXISTS idx_group_parent ON connection_group(parent_id);

COMMENT ON TABLE  connection_group            IS '连接分组：左侧树的文件夹层级';
COMMENT ON COLUMN connection_group.id         IS '主键，雪花 ID（应用层生成）';
COMMENT ON COLUMN connection_group.parent_id  IS '父分组 ID，NULL 表示根节点；删除父分组时级联删除子分组';
COMMENT ON COLUMN connection_group.name       IS '分组名称，同一父节点下唯一';
COMMENT ON COLUMN connection_group.sort_order IS '同级排序值，升序排列';
COMMENT ON COLUMN connection_group.created_at IS '创建时间（带时区）';
COMMENT ON COLUMN connection_group.updated_at IS '最后更新时间（带时区）';

-- ---------- 连接（单表，不按类型拆分）----------
CREATE TABLE IF NOT EXISTS connection (
    id            BIGINT       PRIMARY KEY,
    name          VARCHAR(128) NOT NULL,
    category      VARCHAR(32)  NOT NULL,
    type          VARCHAR(32)  NOT NULL,
    host          VARCHAR(255) NOT NULL DEFAULT '',
    port          INT          NOT NULL DEFAULT 0,
    username      VARCHAR(128) NOT NULL DEFAULT '',
    password_enc  TEXT         NOT NULL DEFAULT '',
    database_name VARCHAR(128) NOT NULL DEFAULT '',
    read_only     BOOLEAN      NOT NULL DEFAULT false,
    group_id      BIGINT       REFERENCES connection_group(id) ON DELETE SET NULL,
    params        JSONB        NOT NULL DEFAULT '{}'::jsonb,
    ssh           JSONB,
    tags          TEXT[]       NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    CONSTRAINT ck_conn_category CHECK (category IN ('database', 'middleware', 'nosql')),
    CONSTRAINT ck_conn_port     CHECK (port BETWEEN 0 AND 65535)
);
CREATE INDEX IF NOT EXISTS idx_conn_group    ON connection(group_id);
CREATE INDEX IF NOT EXISTS idx_conn_category ON connection(category);
CREATE INDEX IF NOT EXISTS idx_conn_type     ON connection(type);
CREATE INDEX IF NOT EXISTS idx_conn_tags     ON connection USING gin (tags);
CREATE INDEX IF NOT EXISTS idx_conn_params   ON connection USING gin (params);

COMMENT ON TABLE  connection               IS '连接配置：左侧树的数据源（数据库 / 中间件 / NoSQL）';
COMMENT ON COLUMN connection.id            IS '主键，雪花 ID（应用层生成，JSON 序列化为字符串）';
COMMENT ON COLUMN connection.name          IS '显示名称，左侧树与标题栏展示';
COMMENT ON COLUMN connection.category      IS '大类：database 数据库 / middleware 中间件 / nosql 非关系型';
COMMENT ON COLUMN connection.type          IS '具体类型：mysql / postgresql / dm / redis / mongodb / es 等';
COMMENT ON COLUMN connection.host          IS '主机地址；ES 存基址的 host 部分';
COMMENT ON COLUMN connection.port          IS '端口，0 表示使用该类型的默认端口';
COMMENT ON COLUMN connection.username      IS '登录用户名（PostgreSQL 保留字 user 的替代命名）';
COMMENT ON COLUMN connection.password_enc  IS '加密后的密码（AES-GCM，密钥内置）';
COMMENT ON COLUMN connection.database_name IS '默认库名；Redis 表示默认 db 序号；ES 表示索引前缀';
COMMENT ON COLUMN connection.read_only     IS '只读连接：为 true 时后端拒绝一切非查询语句';
COMMENT ON COLUMN connection.group_id      IS '所属分组；分组删除时置为 NULL（连接不随之删除）';
COMMENT ON COLUMN connection.params        IS '类型专属参数（JSON）：ssl / charset / authSource / replicaSet / sentinel / indexPattern 等';
COMMENT ON COLUMN connection.ssh           IS 'SSH 隧道配置（JSON）：host / port / user / pass；NULL 表示直连';
COMMENT ON COLUMN connection.tags          IS '标签数组，用于左侧树与全局搜索筛选';
COMMENT ON COLUMN connection.created_at    IS '创建时间';
COMMENT ON COLUMN connection.updated_at    IS '最后更新时间';

-- ---------- 登录用户（避开保留字 user）----------
CREATE TABLE IF NOT EXISTS app_user (
    id            BIGINT       PRIMARY KEY,
    username      VARCHAR(64)  NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    role          VARCHAR(16)  NOT NULL DEFAULT 'user',
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    CONSTRAINT uk_user_username UNIQUE (username),
    CONSTRAINT ck_user_role     CHECK (role IN ('admin', 'user'))
);

COMMENT ON TABLE  app_user               IS '登录用户（cluster 模式启用鉴权时使用）';
COMMENT ON COLUMN app_user.id            IS '主键，雪花 ID';
COMMENT ON COLUMN app_user.username      IS '登录名，全局唯一';
COMMENT ON COLUMN app_user.password_hash IS '密码哈希（bcrypt）';
COMMENT ON COLUMN app_user.role          IS '角色：admin 管理员 / user 普通用户';
COMMENT ON COLUMN app_user.created_at    IS '创建时间';

-- ---------- 审计 ----------
CREATE TABLE IF NOT EXISTS audit (
    id     BIGINT       PRIMARY KEY,
    ts     TIMESTAMPTZ  NOT NULL DEFAULT now(),
    actor  VARCHAR(128) NOT NULL DEFAULT 'local',
    action VARCHAR(32)  NOT NULL,
    target VARCHAR(255) NOT NULL DEFAULT '',
    detail TEXT         NOT NULL DEFAULT '',
    ok     BOOLEAN      NOT NULL DEFAULT true
);
CREATE INDEX IF NOT EXISTS idx_audit_ts     ON audit(ts DESC);
CREATE INDEX IF NOT EXISTS idx_audit_action ON audit(action);
CREATE INDEX IF NOT EXISTS idx_audit_actor  ON audit(actor);

COMMENT ON TABLE  audit        IS '操作审计日志：登录、DDL 等动作留痕';
COMMENT ON COLUMN audit.id     IS '主键，雪花 ID';
COMMENT ON COLUMN audit.ts     IS '发生时间（带时区）';
COMMENT ON COLUMN audit.actor  IS '操作者：cluster 模式为登录用户，否则为 local';
COMMENT ON COLUMN audit.action IS '动作类型：login / login_failed / logout / ddl / export 等';
COMMENT ON COLUMN audit.target IS '目标对象：连接名或 库.表';
COMMENT ON COLUMN audit.detail IS '详情：DDL 存完整 SQL，登录存用户名';
COMMENT ON COLUMN audit.ok     IS '是否执行成功';

-- ---------- DDL 变更历史 ----------
CREATE TABLE IF NOT EXISTS ddl_history (
    id            BIGINT       PRIMARY KEY,
    ts            TIMESTAMPTZ  NOT NULL DEFAULT now(),
    actor         VARCHAR(128) NOT NULL DEFAULT 'local',
    conn_id       BIGINT       REFERENCES connection(id) ON DELETE SET NULL,
    conn_name     VARCHAR(128) NOT NULL DEFAULT '',
    database_name VARCHAR(128) NOT NULL DEFAULT '',
    schema_name   VARCHAR(128) NOT NULL DEFAULT '',
    table_name    VARCHAR(128) NOT NULL DEFAULT '',
    action        VARCHAR(16)  NOT NULL,
    db_type       VARCHAR(32)  NOT NULL DEFAULT '',
    status        VARCHAR(16)  NOT NULL DEFAULT 'ok',
    message       TEXT         NOT NULL DEFAULT '',
    before_def    JSONB,
    after_def     JSONB,
    statements    TEXT         NOT NULL DEFAULT '',
    duration_ms   INT          NOT NULL DEFAULT 0,
    CONSTRAINT ck_ddl_action CHECK (action IN ('create', 'alter')),
    CONSTRAINT ck_ddl_status CHECK (status IN ('ok', 'failed'))
);
CREATE INDEX IF NOT EXISTS idx_ddl_target ON ddl_history
    (conn_id, database_name, schema_name, table_name, ts DESC);
CREATE INDEX IF NOT EXISTS idx_ddl_status ON ddl_history(status);
CREATE INDEX IF NOT EXISTS idx_ddl_ts     ON ddl_history(ts DESC);

COMMENT ON TABLE  ddl_history               IS '表结构变更历史：记录变更前后快照与实际执行的 SQL';
COMMENT ON COLUMN ddl_history.id            IS '主键，雪花 ID';
COMMENT ON COLUMN ddl_history.ts            IS '变更时间（带时区）';
COMMENT ON COLUMN ddl_history.actor         IS '操作者';
COMMENT ON COLUMN ddl_history.conn_id       IS '连接 ID；连接被删除时置为 NULL，历史记录仍保留';
COMMENT ON COLUMN ddl_history.conn_name     IS '当时的连接名快照（连接改名后历史仍显示旧名）';
COMMENT ON COLUMN ddl_history.database_name IS '目标库名（PostgreSQL 一个连接下可有多个库）';
COMMENT ON COLUMN ddl_history.schema_name   IS '模式名（PostgreSQL 为 public，MySQL 为库名）';
COMMENT ON COLUMN ddl_history.table_name    IS '表名';
COMMENT ON COLUMN ddl_history.action        IS '动作：create 建表 / alter 改表';
COMMENT ON COLUMN ddl_history.db_type       IS '数据库类型：mysql / postgresql / dm';
COMMENT ON COLUMN ddl_history.status        IS '执行结果：ok 成功 / failed 失败';
COMMENT ON COLUMN ddl_history.message       IS '失败原因（数据库原始报错），成功时为空';
COMMENT ON COLUMN ddl_history.before_def    IS '变更前的表结构快照（TableDefinition JSON）';
COMMENT ON COLUMN ddl_history.after_def     IS '变更后的表结构快照（仅成功时采集）';
COMMENT ON COLUMN ddl_history.statements    IS '本次实际执行的 SQL（多条以分号换行分隔）';
COMMENT ON COLUMN ddl_history.duration_ms   IS '执行耗时（毫秒）';
