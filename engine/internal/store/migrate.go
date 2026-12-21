package store

import (
	"database/sql"
	"strings"
	"time"

	storesql "omni-console/engine/internal/store/sql"

	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

func (s *SQLStore) migrate() error {
	switch s.driver {
	case DriverPostgres:
		return s.migratePostgres()
	case DriverMySQL:
		return s.migrateMySQL()
	}
	ddl, err := storesql.Load(s.driver)
	if err != nil {
		return err
	}
	if _, err := s.Exec(ddl); err != nil {
		return err
	}

	// ---- 旧库平滑升级（列已存在时忽略错误）----
	// connection：SSH 隧道字段 + category（大类型）
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN ssh_host TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN ssh_port INTEGER NOT NULL DEFAULT 0")
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN ssh_user TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN ssh_pass TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN category TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN group_id TEXT NOT NULL DEFAULT ''")
	// 非数据库连接的 TLS 配置（Redis / MongoDB / ES / Kafka / RabbitMQ / ZooKeeper）
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN ssl_json TEXT NOT NULL DEFAULT '{}'")
	// db_connection：数据库连接完整信息字段
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN db_type TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN host TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN port INTEGER NOT NULL DEFAULT 0")
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN user TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN password_enc TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN database TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN created_at TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT ''")
	// 分组排序号（拖拽排序）：老库补列，列已存在时报错忽略
	_, _ = s.Exec("ALTER TABLE connection_group ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0")

	// ---- 数据迁移 ----
	// 1) 回填 connection.category：数据库类 → database，其余 → 自身 type
	_, _ = s.Exec(`
UPDATE connection SET category = CASE
    WHEN type IN ('mysql','postgresql','dm') THEN 'database'
    ELSE type
END WHERE category = ''`)

	// 2) 数据库类连接：把连接信息搬进 db_connection（不存在则插入）
	_, _ = s.Exec(`
INSERT INTO db_connection
    (connection_id, db_type, host, port, user, password_enc, database,
     remember_password, ssl_json, http_json, advanced_json, created_at, updated_at)
SELECT id, type, host, port, user, password_enc, database,
       0, '{}', '{}', '{}', created_at, updated_at
FROM connection c
WHERE c.category = 'database'
  AND NOT EXISTS (SELECT 1 FROM db_connection d WHERE d.connection_id = c.id)`)

	// 3) 规范化：数据库类连接的主表 type 统一为 'database'（具体类型已存 db_connection.db_type）
	_, _ = s.Exec(`UPDATE connection SET type = 'database' WHERE category = 'database'`)

	// 4) 旧版 db_connection 记录（仅有扩展字段）：从 connection 回填连接信息
	_, _ = s.Exec(`
UPDATE db_connection SET
    db_type      = COALESCE((SELECT c.type         FROM connection c WHERE c.id = db_connection.connection_id), ''),
    host         = COALESCE((SELECT c.host         FROM connection c WHERE c.id = db_connection.connection_id), ''),
    port         = COALESCE((SELECT c.port         FROM connection c WHERE c.id = db_connection.connection_id), 0),
    user         = COALESCE((SELECT c.user         FROM connection c WHERE c.id = db_connection.connection_id), ''),
    password_enc = COALESCE((SELECT c.password_enc FROM connection c WHERE c.id = db_connection.connection_id), ''),
    database     = COALESCE((SELECT c.database     FROM connection c WHERE c.id = db_connection.connection_id), ''),
    created_at   = COALESCE((SELECT c.created_at   FROM connection c WHERE c.id = db_connection.connection_id), '')
WHERE db_type = ''`)

	// ---- 分组迁移 ----
	// 旧版分组表（无 parent_id、name 全局唯一）→ 重建为树形结构
	if err := s.migrateGroupTree(); err != nil {
		return err
	}
	if err := s.ensureDefaultGroup(); err != nil {
		return err
	}
	now := time.Now().UTC().Format(timeLayout)
	// 从旧 group_name 派生分组（已存在同名则跳过）
	_, _ = s.Exec(`
INSERT OR IGNORE INTO connection_group (id, name, created_at, updated_at)
SELECT 'g_' || lower(hex(randomblob(8))), group_name, ?, ?
FROM connection WHERE group_name != '' GROUP BY group_name`, now, now)
	// 回填 connection.group_id（无法匹配时归入默认分组）
	_, _ = s.Exec(`
UPDATE connection SET group_id = COALESCE(
    (SELECT g.id FROM connection_group g WHERE g.name = connection.group_name), ?)
WHERE group_id = ''`, DefaultGroupID)

	return nil
}

// ensureDefaultGroup 确保默认分组存在（根级）。
func (s *SQLStore) ensureDefaultGroup() error {
	now := time.Now().UTC().Format(timeLayout)
	q := s.ignorePrefix() + ` connection_group (id, parent_id, name, created_at, updated_at) VALUES (?, '', ?, ?, ?) ` +
		s.ignoreTail([]string{"id"})
	_, err := s.Exec(q, DefaultGroupID, DefaultGroupName, now, now)
	return err
}

// migrateMySQL MySQL 建表（结构与 SQLite / PostgreSQL 对齐，语法适配）。
func (s *SQLStore) migrateMySQL() error {
	ddl, err := storesql.Load("mysql")
	if err != nil {
		return err
	}
	// go-sql-driver 默认不允许多语句，按分号逐条执行（忽略空语句与注释行）
	for _, stmt := range strings.Split(ddl, ";") {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if _, err := s.Exec(stmt); err != nil {
			return err
		}
	}
	// 老库平滑升级：列已存在时忽略错误（CREATE TABLE IF NOT EXISTS 不会补列）
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN ssl_json TEXT NOT NULL DEFAULT '{}'")
	_, _ = s.Exec("ALTER TABLE connection_group ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT ''")
	return s.ensureDefaultGroup()
}

// migrateGroupTree 将旧版平铺分组表（无 parent_id、name 全局唯一）重建为树形结构。
func (s *SQLStore) migrateGroupTree() error {
	var ddl string
	err := s.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name='connection_group'").Scan(&ddl)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil // 表不存在，DDL 已按新结构创建
		}
		return err
	}
	if strings.Contains(ddl, "parent_id") {
		return nil // 已是新结构
	}
	// 旧结构：重建
	if _, err := s.Exec("ALTER TABLE connection_group RENAME TO connection_group_old"); err != nil {
		return err
	}
	const newDDL = `
CREATE TABLE connection_group (
    id         TEXT PRIMARY KEY,
    parent_id  TEXT NOT NULL DEFAULT '',
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(parent_id, name)
);`
	if _, err := s.Exec(newDDL); err != nil {
		return err
	}
	if _, err := s.Exec(`
INSERT OR IGNORE INTO connection_group (id, parent_id, name, created_at, updated_at)
SELECT id, '', name, created_at, updated_at FROM connection_group_old`); err != nil {
		return err
	}
	_, err = s.Exec("DROP TABLE connection_group_old")
	return err
}

// migratePostgres PostgreSQL 建表（与 SQLite 结构一致，语法适配）。
func (s *SQLStore) migratePostgres() error {
	ddl, err := storesql.Load("postgres")
	if err != nil {
		return err
	}
	if _, err := s.Exec(ddl); err != nil {
		return err
	}
	// 老库平滑升级：列已存在时忽略错误（CREATE TABLE IF NOT EXISTS 不会补列）
	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")
	// 非数据库连接的 TLS 配置（PostgreSQL 元数据库同样需要补列）
	_, _ = s.Exec("ALTER TABLE connection ADD COLUMN ssl_json TEXT NOT NULL DEFAULT '{}'")
	// 分组排序号
	_, _ = s.Exec("ALTER TABLE connection_group ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT ''")
	_, _ = s.Exec("ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT ''")
	// 用旧的 ok/error 回填 result（列不存在时报错忽略）
	_, _ = s.Exec("UPDATE ddl_history SET result = 'ok' WHERE result = '' AND ok = 1")
	_, _ = s.Exec("UPDATE ddl_history SET result = error WHERE result = '' AND ok = 0 AND error != ''")
	_, _ = s.Exec("UPDATE ddl_history SET result = 'failed' WHERE result = ''")
	// 清理历史遗留列（已合并为 result / 不再落盘备份路径）；已删过则报错忽略
	_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN ok")
	_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN error")
	_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN backup_path")

	now := time.Now().UTC().Format(timeLayout)
	_, err = s.Exec(
		`INSERT INTO connection_group (id, parent_id, name, created_at, updated_at)
VALUES (?, '', ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		DefaultGroupID, DefaultGroupName, now, now)
	return err
}
