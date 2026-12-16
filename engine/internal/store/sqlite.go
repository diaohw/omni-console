package store

import (
	"database/sql"
	"strconv"
	"strings"
	"time"

	storesql "omni-console/engine/internal/store/sql"

	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

// 存储驱动标识。
const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
	DriverMySQL    = "mysql"
)

// SQLStore 基于 database/sql 的通用元数据存储实现（SQLite / PostgreSQL / MySQL）。
type SQLStore struct {
	db     *sql.DB
	driver string
}

// q 按方言引用标识符：MySQL 用反引号，PostgreSQL / SQLite 用双引号。
func (s *SQLStore) q(name string) string {
	if s.driver == DriverMySQL {
		return "`" + name + "`"
	}
	return `"` + name + `"`
}

// isMySQL 判断当前方言是否为 MySQL。
func (s *SQLStore) isMySQL() bool { return s.driver == DriverMySQL }

// setAssign 生成 upsert 冲突后的列赋值片段：MySQL 用 VALUES(col)，其余用 excluded.col。
func (s *SQLStore) setAssign(col string) string {
	quoted := s.q(col)
	if s.isMySQL() {
		return quoted + "=VALUES(" + quoted + ")"
	}
	return quoted + "=excluded." + quoted
}

// onConflict 生成 upsert 的冲突处理子句：MySQL 为 ON DUPLICATE KEY UPDATE，其余为 ON CONFLICT ... DO UPDATE SET。
func (s *SQLStore) onConflict(conflictCols, setCols []string) string {
	sets := make([]string, len(setCols))
	for i, c := range setCols {
		sets[i] = s.setAssign(c)
	}
	if s.isMySQL() {
		return "ON DUPLICATE KEY UPDATE " + strings.Join(sets, ", ")
	}
	quoted := make([]string, len(conflictCols))
	for i, c := range conflictCols {
		quoted[i] = s.q(c)
	}
	return "ON CONFLICT(" + strings.Join(quoted, ", ") + ") DO UPDATE SET " + strings.Join(sets, ", ")
}

// ignorePrefix 幂等插入的前缀：SQLite INSERT OR IGNORE，MySQL INSERT IGNORE，PostgreSQL 用普通 INSERT。
func (s *SQLStore) ignorePrefix() string {
	switch s.driver {
	case DriverSQLite:
		return "INSERT OR IGNORE INTO"
	case DriverMySQL:
		return "INSERT IGNORE INTO"
	default:
		return "INSERT INTO"
	}
}

// ignoreTail 幂等插入的尾部冲突处理：PostgreSQL 补 ON CONFLICT ... DO NOTHING，其余为空。
func (s *SQLStore) ignoreTail(conflictCols []string) string {
	if s.isMySQL() || s.driver == DriverSQLite {
		return ""
	}
	quoted := make([]string, len(conflictCols))
	for i, c := range conflictCols {
		quoted[i] = s.q(c)
	}
	return "ON CONFLICT(" + strings.Join(quoted, ", ") + ") DO NOTHING"
}

// fix 把通用占位符 ? 转换为目标驱动的占位符（PostgreSQL 用 $1, $2 ...）。
func (s *SQLStore) fix(q string) string {
	if s.driver != DriverPostgres {
		return q
	}
	var b strings.Builder
	n := 0
	for _, r := range q {
		if r == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *SQLStore) Query(q string, args ...any) (*sql.Rows, error) {
	return s.db.Query(s.fix(q), args...)
}

func (s *SQLStore) QueryRow(q string, args ...any) *sql.Row {
	return s.db.QueryRow(s.fix(q), args...)
}

func (s *SQLStore) Exec(q string, args ...any) (sql.Result, error) {
	return s.db.Exec(s.fix(q), args...)
}

// OpenSQLite 打开（必要时创建）指定路径的 SQLite 数据库并完成迁移。
func OpenSQLite(path string) (*SQLStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if err := (&SQLStore{db: db, driver: DriverSQLite}).migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLStore{db: db, driver: DriverSQLite}, nil
}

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

// user 是保留字，必须按方言引用（PG/SQLite 双引号，MySQL 反引号）。
func (s *SQLStore) connColumns() string {
	return "id,name,category,type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",group_id,group_name,tags_json,extra_json,ssh_host,ssh_port,ssh_user,ssh_pass,ssl_json,created_at,updated_at"
}

func (s *SQLStore) ListConnections() ([]*ConnRecord, error) {
	rows, err := s.Query("SELECT " + s.connColumns() + " FROM connection ORDER BY created_at")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*ConnRecord
	for rows.Next() {
		r, err := scanConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQLStore) GetConnection(id string) (*ConnRecord, error) {
	row := s.QueryRow("SELECT "+s.connColumns()+" FROM connection WHERE id = ?", id)
	return scanConn(row)
}

func (s *SQLStore) SaveConnection(r *ConnRecord) error {
	cols := "id,name,category,type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",group_id,group_name,tags_json,extra_json,ssh_host,ssh_port,ssh_user,ssh_pass,ssl_json,created_at,updated_at"
	placeholders := "?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?"
	upsert := `INSERT INTO connection (` + cols + `) VALUES (` + placeholders + `) ` +
		s.onConflict([]string{"id"}, []string{
			"name", "category", "type", "host", "port", "user", "password_enc", "database",
			"group_id", "group_name", "tags_json", "extra_json", "ssh_host", "ssh_port",
			"ssh_user", "ssh_pass", "ssl_json", "updated_at",
		})
	_, err := s.Exec(upsert,
		r.ID, r.Name, r.Category, r.Type, r.Host, r.Port, r.User, r.PasswordEnc, r.Database, r.GroupID,
		r.GroupName, r.TagsJSON, r.ExtraJSON, r.SSHHost, r.SSHPort, r.SSHUser, r.SSHPassEnc,
		nullJSON(r.SSLJSON),
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)
	return err
}

// nullJSON 空值统一落成 '{}'，避免读出来是空串导致 json.Unmarshal 失败。
func nullJSON(s string) string {
	if strings.TrimSpace(s) == "" {
		return "{}"
	}
	return s
}

func (s *SQLStore) DeleteConnection(id string) error {
	_, err := s.Exec("DELETE FROM connection WHERE id = ?", id)
	return err
}

// ---- 用户 ----

func (s *SQLStore) ListUsers() ([]*UserRecord, error) {
	rows, err := s.Query(`SELECT id, username, password_hash, role, created_at FROM ` + s.q("user") + ` ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UserRecord
	for rows.Next() {
		var r UserRecord
		if err := rows.Scan(&r.ID, &r.Username, &r.PasswordHash, &r.Role, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *SQLStore) GetUser(username string) (*UserRecord, error) {
	var r UserRecord
	err := s.QueryRow(`SELECT id, username, password_hash, role, created_at FROM `+s.q("user")+` WHERE username = ?`, username).
		Scan(&r.ID, &r.Username, &r.PasswordHash, &r.Role, &r.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *SQLStore) SaveUser(r *UserRecord) error {
	upsert := `INSERT INTO ` + s.q("user") + ` (id, username, password_hash, role, created_at)
VALUES (?,?,?,?,?) ` + s.onConflict([]string{"username"}, []string{"password_hash", "role"})
	_, err := s.Exec(upsert, r.ID, r.Username, r.PasswordHash, r.Role, r.CreatedAt)
	return err
}

func (s *SQLStore) DeleteUser(username string) error {
	_, err := s.Exec(`DELETE FROM ` + s.q("user") + ` WHERE username = ?`, username)
	return err
}

// ---- 登录会话（独立表 session）----

func (s *SQLStore) SaveSession(r *SessionRecord) error {
	upsert := `INSERT INTO session (token, username, created_at, expires_at, last_seen)
VALUES (?,?,?,?,?) ` + s.onConflict([]string{"token"}, []string{"username", "expires_at", "last_seen"})
	_, err := s.Exec(upsert, r.Token, r.Username, r.CreatedAt, r.ExpiresAt, r.LastSeen)
	return err
}

func (s *SQLStore) GetSession(token string) (*SessionRecord, error) {
	row := s.QueryRow(`SELECT token, username, created_at, expires_at, last_seen FROM session WHERE token = ?`, token)
	var r SessionRecord
	if err := row.Scan(&r.Token, &r.Username, &r.CreatedAt, &r.ExpiresAt, &r.LastSeen); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *SQLStore) TouchSession(token string, lastSeen, expiresAt int64) error {
	_, err := s.Exec(`UPDATE session SET last_seen = ?, expires_at = ? WHERE token = ?`, lastSeen, expiresAt, token)
	return err
}

func (s *SQLStore) DeleteSession(token string) error {
	_, err := s.Exec(`DELETE FROM session WHERE token = ?`, token)
	return err
}

func (s *SQLStore) DeleteUserSessions(username string) error {
	_, err := s.Exec(`DELETE FROM session WHERE username = ?`, username)
	return err
}

func (s *SQLStore) PurgeExpiredSessions(now int64) error {
	_, err := s.Exec(`DELETE FROM session WHERE expires_at <= ?`, now)
	return err
}

// ---- 审计日志 ----

func (s *SQLStore) ListAudits() ([]*AuditRecord, error) {
	rows, err := s.Query(`SELECT time, ` + s.q("user") + `, action, detail FROM audit ORDER BY id DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AuditRecord
	for rows.Next() {
		var r AuditRecord
		if err := rows.Scan(&r.Time, &r.User, &r.Action, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *SQLStore) AppendAudit(r *AuditRecord) error {
	_, err := s.Exec(`INSERT INTO audit (time, `+s.q("user")+`, action, detail) VALUES (?,?,?,?)`,
		r.Time, r.User, r.Action, r.Detail)
	return err
}

// ---- 数据库连接完整配置（独立表 db_connection）----

func (s *SQLStore) dbConnColumns() string {
	return "connection_id,db_type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at"
}

func (s *SQLStore) GetDBConnection(id string) (*DBConnectionRecord, error) {
	row := s.QueryRow("SELECT "+s.dbConnColumns()+" FROM db_connection WHERE connection_id = ?", id)
	return scanDBConn(row)
}

func (s *SQLStore) ListDBConnections() ([]*DBConnectionRecord, error) {
	rows, err := s.Query("SELECT " + s.dbConnColumns() + " FROM db_connection")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DBConnectionRecord
	for rows.Next() {
		r, err := scanDBConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQLStore) SaveDBConnection(r *DBConnectionRecord) error {
	remember := 0
	if r.RememberPassword {
		remember = 1
	}
	readOnly := 0
	if r.ReadOnly {
		readOnly = 1
	}
	cols := "connection_id,db_type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at"
	upsert := `INSERT INTO db_connection (` + cols + `) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?) ` +
		s.onConflict([]string{"connection_id"}, []string{
			"db_type", "host", "port", "user", "password_enc", "database",
			"remember_password", "read_only", "ssl_json", "http_json", "advanced_json", "updated_at",
		})
	_, err := s.Exec(upsert,
		r.ConnectionID, r.DBType, r.Host, r.Port, r.User, r.PasswordEnc, r.Database,
		remember, readOnly, r.SSLJSON, r.HTTPJSON, r.AdvancedJSON,
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)
	return err
}

func (s *SQLStore) DeleteDBConnection(id string) error {
	_, err := s.Exec("DELETE FROM db_connection WHERE connection_id = ?", id)
	return err
}

// ---- 连接分组（独立表 connection_group）----

const groupColumns = "id,parent_id,name,sort_order,created_at,updated_at"

func (s *SQLStore) ListGroups() ([]*GroupRecord, error) {
	// 同级按 sort_order 排；同号（老数据都是 0）时退回创建时间，保证顺序稳定
	rows, err := s.Query(
		"SELECT " + groupColumns + " FROM connection_group ORDER BY parent_id, sort_order, created_at",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*GroupRecord
	for rows.Next() {
		r, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQLStore) GetGroup(id string) (*GroupRecord, error) {
	row := s.QueryRow("SELECT "+groupColumns+" FROM connection_group WHERE id = ?", id)
	return scanGroup(row)
}

func (s *SQLStore) GetGroupByName(name string) (*GroupRecord, error) {
	row := s.QueryRow("SELECT "+groupColumns+" FROM connection_group WHERE name = ?", name)
	return scanGroup(row)
}

func (s *SQLStore) SaveGroup(r *GroupRecord) error {
	upsert := `INSERT INTO connection_group (id, parent_id, name, sort_order, created_at, updated_at)
VALUES (?,?,?,?,?,?) ` + s.onConflict([]string{"id"}, []string{"parent_id", "name", "sort_order", "updated_at"})
	_, err := s.Exec(upsert,
		r.ID, r.ParentID, r.Name, r.Sort,
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)
	return err
}

// ReorderGroups 按 ids 的先后把同父级分组的 sort_order 重写为 0..n-1。
// 不在 ids 里的同父级分组不会被动到，排在被重排的这些之后。
func (s *SQLStore) ReorderGroups(parentID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	// 走 s.fix 把 ? 换成 Postgres 的 $N（SQLite/MySQL 原样）
	stmt, err := tx.Prepare(s.fix(
		"UPDATE connection_group SET sort_order = ?, updated_at = ? WHERE id = ? AND parent_id = ?",
	))
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	now := time.Now().UTC().Format(timeLayout)
	for i, id := range ids {
		if _, err := stmt.Exec(i, now, id, parentID); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLStore) DeleteGroup(id string) error {
	_, err := s.Exec("DELETE FROM connection_group WHERE id = ?", id)
	return err
}

func (s *SQLStore) CountConnectionsInGroup(groupID string) (int, error) {
	var n int
	err := s.QueryRow("SELECT COUNT(*) FROM connection WHERE group_id = ?", groupID).Scan(&n)
	return n, err
}

func (s *SQLStore) MoveConnectionsToGroup(fromID, toID string) error {
	_, err := s.Exec("UPDATE connection SET group_id = ? WHERE group_id = ?", toID, fromID)
	return err
}

func scanGroup(sc scanner) (*GroupRecord, error) {
	var r GroupRecord
	var createdAt, updatedAt string
	err := sc.Scan(&r.ID, &r.ParentID, &r.Name, &r.Sort, &createdAt, &updatedAt)
	if err != nil {
		return nil, err
	}
	r.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	r.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	return &r, nil
}

func (s *SQLStore) Close() error {
	return s.db.Close()
}

const timeLayout = "2006-01-02 15:04:05.999999999Z07:00"

// scanner 兼容 *sql.Row 与 *sql.Rows 的 Scan。
type scanner interface {
	Scan(dest ...any) error
}

func scanConn(sc scanner) (*ConnRecord, error) {
	var r ConnRecord
	var createdAt, updatedAt string
	err := sc.Scan(
		&r.ID, &r.Name, &r.Category, &r.Type, &r.Host, &r.Port, &r.User, &r.PasswordEnc, &r.Database,
		&r.GroupID, &r.GroupName, &r.TagsJSON, &r.ExtraJSON,
		&r.SSHHost, &r.SSHPort, &r.SSHUser, &r.SSHPassEnc, &r.SSLJSON,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return nil, err
	}
	r.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	r.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	return &r, nil
}

func scanDBConn(sc scanner) (*DBConnectionRecord, error) {
	var r DBConnectionRecord
	var remember, readOnly int
	var createdAt, updatedAt string
	err := sc.Scan(
		&r.ConnectionID, &r.DBType, &r.Host, &r.Port, &r.User, &r.PasswordEnc, &r.Database,
		&remember, &readOnly, &r.SSLJSON, &r.HTTPJSON, &r.AdvancedJSON,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return nil, err
	}
	r.RememberPassword = remember != 0
	r.ReadOnly = readOnly != 0
	r.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	r.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	return &r, nil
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

// ---- DDL 变更历史 ----

func (s *SQLStore) ddlHistoryColumns() string {
	return "id,ts," + s.q("user") + ",conn_id,conn_name,database_name,schema_name,table_name,action,db_type,before_json,after_json,statements,result,duration_ms"
}

func (s *SQLStore) AppendDDLHistory(r *DDLHistoryRecord) error {
	result := r.Result
	if result == "" {
		result = ResultOK
	}
	_, err := s.Exec(`INSERT INTO ddl_history
(ts,`+s.q("user")+`,conn_id,conn_name,database_name,schema_name,table_name,action,db_type,before_json,after_json,statements,result,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Database, r.Schema, r.Table, r.Action,
		r.DBType, r.BeforeJSON, r.AfterJSON, r.Statements, result, r.DurationMs,
	)
	return err
}

// ListDDLHistory 按时间倒序返回变更历史；connID / table 为空表示不过滤。
func (s *SQLStore) ListDDLHistory(connID, table string, limit int) ([]*DDLHistoryRecord, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q := "SELECT " + s.ddlHistoryColumns() + " FROM ddl_history WHERE 1=1"
	args := []any{}
	if connID != "" {
		q += " AND conn_id = ?"
		args = append(args, connID)
	}
	if table != "" {
		q += " AND table_name = ?"
		args = append(args, table)
	}
	q += " ORDER BY ts DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*DDLHistoryRecord
	for rows.Next() {
		var r DDLHistoryRecord
		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Database,
			&r.Schema, &r.Table, &r.Action, &r.DBType, &r.BeforeJSON, &r.AfterJSON,
			&r.Statements, &r.Result, &r.DurationMs); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// ---- ER 图布局（er_layout）----

// GetERLayout 读取某个连接某个模式的 ER 图布局；不存在时返回 sql.ErrNoRows。
func (s *SQLStore) GetERLayout(connID, schema string) (*ERLayoutRecord, error) {
	row := s.QueryRow(
		`SELECT conn_id, schema_name, layout_json, updated_at FROM er_layout WHERE conn_id = ? AND schema_name = ?`,
		connID, schema)
	var r ERLayoutRecord
	var updated string
	if err := row.Scan(&r.ConnID, &r.Schema, &r.LayoutJSON, &updated); err != nil {
		return nil, err
	}
	if t, err := time.Parse(time.RFC3339Nano, updated); err == nil {
		r.UpdatedAt = t
	}
	return &r, nil
}

// SaveERLayout 保存（覆盖）布局。
func (s *SQLStore) SaveERLayout(r *ERLayoutRecord) error {
	ts := r.UpdatedAt.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	upsert := `INSERT INTO er_layout (conn_id, schema_name, layout_json, updated_at)
VALUES (?,?,?,?) ` + s.onConflict([]string{"conn_id", "schema_name"}, []string{"layout_json", "updated_at"})
	_, err := s.Exec(upsert, r.ConnID, r.Schema, r.LayoutJSON, ts.Format(time.RFC3339Nano))
	return err
}

// DeleteERLayout 删除布局（前端「重新布局」后回到自动网格）。
func (s *SQLStore) DeleteERLayout(connID, schema string) error {
	_, err := s.Exec(`DELETE FROM er_layout WHERE conn_id = ? AND schema_name = ?`, connID, schema)
	return err
}

// ---- 用户偏好（user_pref）----

// ListPrefs 读取某用户的全部偏好。
func (s *SQLStore) ListPrefs(userID string) (map[string]string, error) {
	rows, err := s.Query(`SELECT `+s.q("key")+`, `+s.q("value")+` FROM user_pref WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SavePrefs 批量写入偏好：value 非空为 upsert，空串表示删除该键。
// 放在一个事务里，避免「改了一半」的中间状态。
func (s *SQLStore) SavePrefs(userID string, kv map[string]string) error {
	if len(kv) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	keyCol := s.q("key")
	valCol := s.q("value")
	for k, v := range kv {
		if v == "" {
			if _, err := tx.Exec(s.fix(`DELETE FROM user_pref WHERE user_id = ? AND `+keyCol+` = ?`), userID, k); err != nil {
				_ = tx.Rollback()
				return err
			}
			continue
		}
		upsert := `INSERT INTO user_pref (user_id, ` + keyCol + `, ` + valCol + `, updated_at) VALUES (?,?,?,?) ` +
			s.onConflict([]string{"user_id", "key"}, []string{"value", "updated_at"})
		if _, err := tx.Exec(s.fix(upsert), userID, k, v, now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// DeletePrefs 清空某用户的全部偏好（登出/重置界面时使用）。
func (s *SQLStore) DeletePrefs(userID string) error {
	_, err := s.Exec(`DELETE FROM user_pref WHERE user_id = ?`, userID)
	return err
}
