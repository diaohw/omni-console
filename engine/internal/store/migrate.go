package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"omni-console/engine/internal/store/migration"
	storesql "omni-console/engine/internal/store/sql"

	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

// migrate 把元数据库结构升级到最新版本。
//
// 结构定义已收敛为版本化脚本（engine/internal/store/migration/sql/<dialect>/），
// 这里只保留三件事：
//   - 探测是否既有库（决定走基线对齐还是直接建表）；
//   - 既有库的一次性历史补偿（v0.8.0 及更早版本靠逐条 ALTER 补结构，需要对齐）；
//   - 每次启动都要保证的运行期不变量（默认分组）。
func (s *SQLStore) migrate() error {
	ctx := context.Background()
	if err := migration.Run(ctx, s.db, s.driver, s.hasExistingSchema, s.legacyCompat); err != nil {
		return err
	}
	// 默认分组是运行期不变量，不属于结构版本的一部分。
	return s.ensureDefaultGroup()
}

// hasExistingSchema 判断元数据库里是否已有业务表。
// 有表说明是从 v0.8.0 及更早版本升级上来的既有库，需要走基线对齐而不是重放 init。
func (s *SQLStore) hasExistingSchema() (bool, error) {
	var q string
	switch s.driver {
	case DriverPostgres:
		q = `SELECT count(*) FROM information_schema.tables
		      WHERE table_schema = current_schema() AND table_name = 'connection'`
	case DriverMySQL:
		q = `SELECT count(*) FROM information_schema.tables
		      WHERE table_schema = DATABASE() AND table_name = 'connection'`
	default:
		q = `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'connection'`
	}
	var n int
	if err := s.QueryRow(q).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// legacyCompat 对既有库执行一次性历史补偿，把结构对齐到 v1.0 基线。
// 只在新发现的既有库上跑一次；新库由 00001_init.sql 直接建成完整结构。
func (s *SQLStore) legacyCompat() error {
	switch s.driver {
	case DriverPostgres:
		return s.compatPostgres()
	case DriverMySQL:
		return s.compatMySQL()
	}
	return s.compatSQLite()
}

// applyDDL 按方言执行幂等建表脚本。
// MySQL 的驱动默认不允许多语句，按分号逐条执行（忽略空语句）。
func (s *SQLStore) applyDDL() error {
	ddl, err := storesql.Load(s.driver)
	if err != nil {
		return err
	}
	if s.driver != DriverMySQL {
		_, err := s.Exec(ddl)
		return err
	}
	for _, stmt := range strings.Split(ddl, ";") {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if _, err := s.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

// compatSQLite 把 SQLite 既有库对齐到 v1.0。
func (s *SQLStore) compatSQLite() error {
	// 1) 先补齐可能缺失的表（非常老的库可能没有 db_connection / er_layout 等）。
	if err := s.applyDDL(); err != nil {
		return err
	}
	// 2) 补列：列已存在时忽略错误（SQLite 没有 ADD COLUMN IF NOT EXISTS）。
	//    新增列请改为在 migration/sql/sqlite 下追加版本脚本，不要继续往这里加。
	for _, stmt := range []string{
		"ALTER TABLE connection ADD COLUMN ssh_host TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE connection ADD COLUMN ssh_port INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE connection ADD COLUMN ssh_user TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE connection ADD COLUMN ssh_pass TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE connection ADD COLUMN category TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE connection ADD COLUMN group_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE connection ADD COLUMN ssl_json TEXT NOT NULL DEFAULT '{}'",
		"ALTER TABLE connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE db_connection ADD COLUMN db_type TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE db_connection ADD COLUMN host TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE db_connection ADD COLUMN port INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE db_connection ADD COLUMN user TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE db_connection ADD COLUMN password_enc TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE db_connection ADD COLUMN database TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE db_connection ADD COLUMN created_at TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE connection_group ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0",
	} {
		_, _ = s.Exec(stmt)
	}

	// 3) 数据回填：旧版的连接分类与连接信息分表。
	_, _ = s.Exec(`
UPDATE connection SET category = CASE
    WHEN type IN ('mysql','postgresql','dm') THEN 'database'
    ELSE type
END WHERE category = ''`)

	_, _ = s.Exec(`
INSERT INTO db_connection
    (connection_id, db_type, host, port, user, password_enc, database,
     remember_password, ssl_json, http_json, advanced_json, created_at, updated_at)
SELECT id, type, host, port, user, password_enc, database,
       0, '{}', '{}', '{}', created_at, updated_at
FROM connection c
WHERE c.category = 'database'
  AND NOT EXISTS (SELECT 1 FROM db_connection d WHERE d.connection_id = c.id)`)

	_, _ = s.Exec(`UPDATE connection SET type = 'database' WHERE category = 'database'`)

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

	// 4) 分组从平铺结构迁移为树形结构。
	if err := s.migrateGroupTree(); err != nil {
		return err
	}
	if err := s.ensureDefaultGroup(); err != nil {
		return err
	}
	now := time.Now().UTC().Format(timeLayout)
	_, _ = s.Exec(`
INSERT OR IGNORE INTO connection_group (id, name, created_at, updated_at)
SELECT 'g_' || lower(hex(randomblob(8))), group_name, ?, ?
FROM connection WHERE group_name != '' GROUP BY group_name`, now, now)
	_, _ = s.Exec(`
UPDATE connection SET group_id = COALESCE(
    (SELECT g.id FROM connection_group g WHERE g.name = connection.group_name), ?)
WHERE group_id = ''`, DefaultGroupID)

	return nil
}

// compatMySQL 把 MySQL 既有库对齐到 v1.0。
func (s *SQLStore) compatMySQL() error {
	if err := s.applyDDL(); err != nil {
		return err
	}
	// 列已存在时忽略错误；新增列请改为追加版本脚本。
	for _, stmt := range []string{
		"ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE connection ADD COLUMN ssl_json TEXT NOT NULL DEFAULT '{}'",
		"ALTER TABLE connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE connection_group ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT ''",
	} {
		_, _ = s.Exec(stmt)
	}
	return nil
}

// compatPostgres 把 PostgreSQL 既有库对齐到 v1.0。
func (s *SQLStore) compatPostgres() error {
	if err := s.applyDDL(); err != nil {
		return err
	}
	// 列已存在时忽略错误；新增列请改为追加版本脚本。
	for _, stmt := range []string{
		"ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE connection ADD COLUMN ssl_json TEXT NOT NULL DEFAULT '{}'",
		"ALTER TABLE connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE connection_group ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE ddl_history ADD COLUMN database_name TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN result TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN db_type TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN before_json TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE ddl_history ADD COLUMN after_json TEXT NOT NULL DEFAULT ''",
	} {
		_, _ = s.Exec(stmt)
	}
	// 用旧的 ok/error 回填 result（列不存在时报错忽略）。
	_, _ = s.Exec("UPDATE ddl_history SET result = 'ok' WHERE result = '' AND ok = 1")
	_, _ = s.Exec("UPDATE ddl_history SET result = error WHERE result = '' AND ok = 0 AND error != ''")
	_, _ = s.Exec("UPDATE ddl_history SET result = 'failed' WHERE result = ''")
	// 清理历史遗留列（已合并为 result）；已删过则报错忽略。
	_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN ok")
	_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN error")
	_, _ = s.Exec("ALTER TABLE ddl_history DROP COLUMN backup_path")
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

// migrateGroupTree 将旧版平铺分组表（无 parent_id、name 全局唯一）重建为树形结构。
// 仅 SQLite 需要（重建表的方式在 PostgreSQL / MySQL 上行为不同，且这两个后端历史较短）。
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
