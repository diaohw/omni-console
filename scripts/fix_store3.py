# -*- coding: utf-8 -*-
"""为 PostgreSQL 兼容性统一给保留字 user 加双引号，并注入 PG 迁移分支。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
src = io.open(P, encoding="utf-8").read()

# 1) user 保留字统一加双引号（SQLite 同样支持）
src = src.replace("FROM user ORDER BY", 'FROM "user" ORDER BY')
src = src.replace("FROM user WHERE", 'FROM "user" WHERE')
src = src.replace("INTO user (", 'INTO "user" (')
src = src.replace("DELETE FROM user WHERE", 'DELETE FROM "user" WHERE')
src = src.replace("SELECT time, user, action, detail FROM audit", 'SELECT time, "user", action, detail FROM audit')
src = src.replace("INSERT INTO audit (time, user, action, detail)", 'INSERT INTO audit (time, "user", action, detail)')

# 2) migrate 入口加 PG 分支
src = src.replace(
    "func (s *SQLStore) migrate() error {\n\tconst ddl = `",
    "func (s *SQLStore) migrate() error {\n\tif s.driver == DriverPostgres {\n\t\treturn s.migratePostgres()\n\t}\n\tconst ddl = `",
    1,
)

PG_MIGRATE = '''

// migratePostgres PostgreSQL 建表（与 SQLite 结构一致，语法适配）。
func (s *SQLStore) migratePostgres() error {
\tconst ddl = `
CREATE TABLE IF NOT EXISTS connection (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    category     TEXT NOT NULL DEFAULT '',
    type         TEXT NOT NULL,
    host         TEXT NOT NULL,
    port         INTEGER NOT NULL,
    "user"       TEXT NOT NULL,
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
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS "user" (
    id            TEXT PRIMARY KEY,
    username      TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'user',
    created_at    BIGINT NOT NULL
);
CREATE TABLE IF NOT EXISTS audit (
    id     BIGSERIAL PRIMARY KEY,
    time   BIGINT NOT NULL,
    "user" TEXT NOT NULL,
    action TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS db_connection (
    connection_id     TEXT PRIMARY KEY,
    db_type           TEXT NOT NULL DEFAULT '',
    host              TEXT NOT NULL DEFAULT '',
    port              INTEGER NOT NULL DEFAULT 0,
    "user"            TEXT NOT NULL DEFAULT '',
    password_enc      TEXT NOT NULL DEFAULT '',
    database          TEXT NOT NULL DEFAULT '',
    remember_password INTEGER NOT NULL DEFAULT 0,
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
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(parent_id, name)
);`
\tif _, err := s.Exec(ddl); err != nil {
\t\treturn err
\t}
\tnow := time.Now().UTC().Format(timeLayout)
\t_, err := s.Exec(
\t\t`INSERT INTO connection_group (id, parent_id, name, created_at, updated_at)
VALUES (?, '', ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
\t\tDefaultGroupID, DefaultGroupName, now, now)
\treturn err
}
'''

# 插入到文件末尾
src = src.rstrip() + "\n" + PG_MIGRATE

io.open(P, "w", encoding="utf-8").write(src)
print("ok")
