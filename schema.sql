-- ============================================================
-- omni_console schema dump (元数据库)
-- ============================================================

-- ---------- audit ----------
CREATE TABLE "audit" (
  "id"             bigint NOT NULL DEFAULT nextval('audit_id_seq'::regclass),
  "time"           bigint NOT NULL,
  "user"           text NOT NULL,
  "action"         text NOT NULL,
  "detail"         text NOT NULL DEFAULT ''::text,
  PRIMARY KEY ("id")
);
COMMENT ON TABLE "audit" IS '操作审计日志：登录、DDL 等动作留痕';
COMMENT ON COLUMN "audit"."id" IS '自增主键';
COMMENT ON COLUMN "audit"."time" IS '操作时间（unix 秒）';
COMMENT ON COLUMN "audit"."user" IS '操作者：cluster 模式为登录用户，否则为 local';
COMMENT ON COLUMN "audit"."action" IS '动作类型：login / login_failed / logout / ddl';
COMMENT ON COLUMN "audit"."detail" IS '详情：DDL 存 SQL，登录存用户名';


-- ---------- connection ----------
CREATE TABLE "connection" (
  "id"             text NOT NULL,
  "name"           text NOT NULL,
  "category"       text NOT NULL DEFAULT ''::text,
  "type"           text NOT NULL,
  "host"           text NOT NULL,
  "port"           int NOT NULL,
  "user"           text NOT NULL,
  "password_enc"   text NOT NULL DEFAULT ''::text,
  "database"       text NOT NULL DEFAULT ''::text,
  "group_id"       text NOT NULL DEFAULT ''::text,
  "group_name"     text NOT NULL DEFAULT ''::text,
  "tags_json"      text NOT NULL DEFAULT '[]'::text,
  "extra_json"     text NOT NULL DEFAULT '{}'::text,
  "ssh_host"       text NOT NULL DEFAULT ''::text,
  "ssh_port"       int NOT NULL DEFAULT 0,
  "ssh_user"       text NOT NULL DEFAULT ''::text,
  "ssh_pass"       text NOT NULL DEFAULT ''::text,
  "created_at"     text NOT NULL,
  "updated_at"     text NOT NULL,
  PRIMARY KEY ("id")
);
COMMENT ON TABLE "connection" IS '连接配置：左侧树的数据源（数据库 / 中间件 / NoSQL）';
COMMENT ON COLUMN "connection"."id" IS '连接 ID（32 位 hex，稳定主键）';
COMMENT ON COLUMN "connection"."name" IS '显示名称';
COMMENT ON COLUMN "connection"."category" IS '分类：database / middleware / nosql 等';
COMMENT ON COLUMN "connection"."type" IS '类型：mysql / postgresql / dm / redis / mongodb …';
COMMENT ON COLUMN "connection"."host" IS '主机';
COMMENT ON COLUMN "connection"."port" IS '端口';
COMMENT ON COLUMN "connection"."user" IS '登录用户名';
COMMENT ON COLUMN "connection"."password_enc" IS '加密后的密码';
COMMENT ON COLUMN "connection"."database" IS '默认库名';
COMMENT ON COLUMN "connection"."group_id" IS '所属分组 ID';
COMMENT ON COLUMN "connection"."group_name" IS '所属分组名（冗余，避免连表）';
COMMENT ON COLUMN "connection"."tags_json" IS '标签数组（JSON）';
COMMENT ON COLUMN "connection"."extra_json" IS '扩展参数（JSON）';
COMMENT ON COLUMN "connection"."ssh_host" IS 'SSH 隧道主机';
COMMENT ON COLUMN "connection"."ssh_port" IS 'SSH 隧道端口';
COMMENT ON COLUMN "connection"."ssh_user" IS 'SSH 隧道用户';
COMMENT ON COLUMN "connection"."ssh_pass" IS 'SSH 隧道密码（加密）';
COMMENT ON COLUMN "connection"."created_at" IS '创建时间';
COMMENT ON COLUMN "connection"."updated_at" IS '更新时间';


-- ---------- connection_group ----------
CREATE TABLE "connection_group" (
  "id"             text NOT NULL,
  "parent_id"      text NOT NULL DEFAULT ''::text,
  "name"           text NOT NULL,
  "created_at"     text NOT NULL,
  "updated_at"     text NOT NULL,
  PRIMARY KEY ("id")
);
COMMENT ON TABLE "connection_group" IS '连接分组：左侧树的文件夹层级';
COMMENT ON COLUMN "connection_group"."id" IS '分组 ID';
COMMENT ON COLUMN "connection_group"."parent_id" IS '父分组 ID（预留，当前为平铺一层）';
COMMENT ON COLUMN "connection_group"."name" IS '分组名';
COMMENT ON COLUMN "connection_group"."created_at" IS '创建时间';
COMMENT ON COLUMN "connection_group"."updated_at" IS '更新时间';


CREATE UNIQUE INDEX connection_group_parent_id_name_key ON public.connection_group USING btree (parent_id, name);

-- ---------- db_connection ----------
CREATE TABLE "db_connection" (
  "connection_id"  text NOT NULL,
  "db_type"        text NOT NULL DEFAULT ''::text,
  "host"           text NOT NULL DEFAULT ''::text,
  "port"           int NOT NULL DEFAULT 0,
  "user"           text NOT NULL DEFAULT ''::text,
  "password_enc"   text NOT NULL DEFAULT ''::text,
  "database"       text NOT NULL DEFAULT ''::text,
  "remember_password" int NOT NULL DEFAULT 0,
  "ssl_json"       text NOT NULL DEFAULT '{}'::text,
  "http_json"      text NOT NULL DEFAULT '{}'::text,
  "advanced_json"  text NOT NULL DEFAULT '{}'::text,
  "created_at"     text NOT NULL DEFAULT ''::text,
  "updated_at"     text NOT NULL,
  "read_only"      int NOT NULL DEFAULT 0,
  PRIMARY KEY ("connection_id")
);
COMMENT ON TABLE "db_connection" IS '数据库连接专属参数：1:1 关联 connection.id';
COMMENT ON COLUMN "db_connection"."connection_id" IS '关联 connection.id';
COMMENT ON COLUMN "db_connection"."db_type" IS '数据库类型（冗余，便于独立查询）';
COMMENT ON COLUMN "db_connection"."host" IS '主机';
COMMENT ON COLUMN "db_connection"."port" IS '端口';
COMMENT ON COLUMN "db_connection"."user" IS '登录用户名';
COMMENT ON COLUMN "db_connection"."password_enc" IS '加密后的密码';
COMMENT ON COLUMN "db_connection"."database" IS '数据库名';
COMMENT ON COLUMN "db_connection"."remember_password" IS '是否记住密码（1/0）';
COMMENT ON COLUMN "db_connection"."ssl_json" IS 'SSL 配置（JSON）';
COMMENT ON COLUMN "db_connection"."http_json" IS 'HTTP 代理 / 超时配置（JSON）';
COMMENT ON COLUMN "db_connection"."advanced_json" IS '高级参数（JSON）';
COMMENT ON COLUMN "db_connection"."created_at" IS '创建时间';
COMMENT ON COLUMN "db_connection"."updated_at" IS '更新时间';
COMMENT ON COLUMN "db_connection"."read_only" IS '只读连接（1 = 拒绝一切写操作）';


-- ---------- ddl_history ----------
CREATE TABLE "ddl_history" (
  "id"             bigint NOT NULL DEFAULT nextval('ddl_history_id_seq'::regclass),
  "ts"             bigint NOT NULL DEFAULT 0,
  "user"           text NOT NULL DEFAULT ''::text,
  "conn_id"        text NOT NULL DEFAULT ''::text,
  "conn_name"      text NOT NULL DEFAULT ''::text,
  "schema_name"    text NOT NULL DEFAULT ''::text,
  "table_name"     text NOT NULL DEFAULT ''::text,
  "action"         text NOT NULL DEFAULT 'alter'::text,
  "before_ddl"     text NOT NULL DEFAULT ''::text,
  "statements"     text NOT NULL DEFAULT ''::text,
  "duration_ms"    bigint NOT NULL DEFAULT 0,
  "database_name"  text NOT NULL DEFAULT ''::text,
  "result"         text NOT NULL DEFAULT ''::text,
  "db_type"        text NOT NULL DEFAULT ''::text,
  "before_json"    text NOT NULL DEFAULT ''::text,
  "after_json"     text NOT NULL DEFAULT ''::text,
  PRIMARY KEY ("id")
);
COMMENT ON TABLE "ddl_history" IS '表结构变更历史：记录变更前后快照与实际执行的 SQL';
COMMENT ON COLUMN "ddl_history"."id" IS '自增主键';
COMMENT ON COLUMN "ddl_history"."ts" IS '变更时间（unix 秒）';
COMMENT ON COLUMN "ddl_history"."user" IS '操作者';
COMMENT ON COLUMN "ddl_history"."conn_id" IS '连接 ID（不含库名）';
COMMENT ON COLUMN "ddl_history"."conn_name" IS '当时的连接名快照';
COMMENT ON COLUMN "ddl_history"."schema_name" IS '模式名（PG 的 public / MySQL 为库名）';
COMMENT ON COLUMN "ddl_history"."table_name" IS '表名';
COMMENT ON COLUMN "ddl_history"."action" IS '动作：create / alter';
COMMENT ON COLUMN "ddl_history"."before_ddl" IS '[已废弃] 旧版存变更前的 DDL 文本，改用 before_json';
COMMENT ON COLUMN "ddl_history"."statements" IS '本次实际执行的 SQL（多条以 ; 换行分隔）';
COMMENT ON COLUMN "ddl_history"."duration_ms" IS '执行耗时（毫秒）';
COMMENT ON COLUMN "ddl_history"."database_name" IS '目标库名（PG 一个连接下有多库）';
COMMENT ON COLUMN "ddl_history"."result" IS '执行结果：ok 或失败原因';
COMMENT ON COLUMN "ddl_history"."db_type" IS '数据库类型：mysql / postgresql / dm';
COMMENT ON COLUMN "ddl_history"."before_json" IS '变更前的表结构快照（TableDefinition JSON）';
COMMENT ON COLUMN "ddl_history"."after_json" IS '变更后的表结构快照（仅成功时采集）';


CREATE INDEX idx_ddl_history_target ON public.ddl_history USING btree (conn_id, schema_name, table_name, ts);

-- ---------- user ----------
CREATE TABLE "user" (
  "id"             text NOT NULL,
  "username"       text NOT NULL,
  "password_hash"  text NOT NULL,
  "role"           text NOT NULL DEFAULT 'user'::text,
  "created_at"     bigint NOT NULL,
  PRIMARY KEY ("id")
);
COMMENT ON TABLE "user" IS '登录用户（cluster 模式启用鉴权时使用）';
COMMENT ON COLUMN "user"."id" IS '用户 ID';
COMMENT ON COLUMN "user"."username" IS '登录名（唯一）';
COMMENT ON COLUMN "user"."password_hash" IS '密码哈希（bcrypt）';
COMMENT ON COLUMN "user"."role" IS '角色：admin / user';
COMMENT ON COLUMN "user"."created_at" IS '创建时间（unix 秒）';


CREATE UNIQUE INDEX user_username_key ON public."user" USING btree (username);

