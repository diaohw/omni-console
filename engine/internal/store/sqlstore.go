package store

import (
	"database/sql"
	"strconv"
	"strings"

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
	// SQLite 单写者模型：串行化连接并设置忙等待，避免备份调度/前端轮询等并发读写触发 SQLITE_BUSY。
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := (&SQLStore{db: db, driver: DriverSQLite}).migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLStore{db: db, driver: DriverSQLite}, nil
}

func (s *SQLStore) Close() error {
	return s.db.Close()
}

const timeLayout = "2006-01-02 15:04:05.999999999Z07:00"

// scanner 兼容 *sql.Row 与 *sql.Rows 的 Scan。
type scanner interface {
	Scan(dest ...any) error
}
