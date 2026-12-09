# -*- coding: utf-8 -*-
"""把 SQLiteStore 通用化为 SQLStore（支持 PostgreSQL 占位符转换）。"""
import io
import re

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"

HEADER_OLD = """// SQLiteStore 基于纯 Go SQLite 的本地存储实现。
type SQLiteStore struct {
\tdb *sql.DB
}"""

HEADER_NEW = """// 存储驱动标识。
const (
\tDriverSQLite   = "sqlite"
\tDriverPostgres = "postgres"
)

// SQLStore 基于 database/sql 的通用元数据存储实现（SQLite / PostgreSQL）。
type SQLStore struct {
\tdb     *sql.DB
\tdriver string
}

// fix 把通用占位符 ? 转换为目标驱动的占位符（PostgreSQL 用 $1, $2 ...）。
func (s *SQLStore) fix(q string) string {
\tif s.driver != DriverPostgres {
\t\treturn q
\t}
\tvar b strings.Builder
\tn := 0
\tfor _, r := range q {
\t\tif r == '?' {
\t\t\tn++
\t\t\tb.WriteByte('$')
\t\t\tb.WriteString(strconv.Itoa(n))
\t\t\tcontinue
\t\t}
\t\tb.WriteRune(r)
\t}
\treturn b.String()
}

func (s *SQLStore) Query(q string, args ...any) (*sql.Rows, error) {
\treturn s.db.Query(s.fix(q), args...)
}

func (s *SQLStore) QueryRow(q string, args ...any) *sql.Row {
\treturn s.db.QueryRow(s.fix(q), args...)
}

func (s *SQLStore) Exec(q string, args ...any) (sql.Result, error) {
\treturn s.db.Exec(s.fix(q), args...)
}"""

src = io.open(P, encoding="utf-8").read()

assert HEADER_OLD in src, "结构体定义未匹配"
src = src.replace(HEADER_OLD, HEADER_NEW)

# 接收者改名
src = src.replace("(s *SQLiteStore)", "(s *SQLStore)")
src = src.replace("&SQLiteStore{db: db}", "&SQLStore{db: db, driver: DriverSQLite}")

# s.db.X( -> s.X(
for m in ("Query", "QueryRow", "Exec", "Prepare"):
    src = src.replace("s.db." + m + "(", "s." + m + "(")

# migrate 改为方法
src = src.replace(
    "func migrate(db *sql.DB) error {",
    "func (s *SQLStore) migrate() error {",
)
src = src.replace(
    "if err := migrate(db); err != nil {",
    "if err := (&SQLStore{db: db, driver: DriverSQLite}).migrate(); err != nil {",
)

# migrate 内残留的裸 db.X
src = re.sub(r"(?<![\w.])db\.Exec\(", "s.Exec(", src)
src = re.sub(r"(?<![\w.])db\.QueryRowContext\(", "s.QueryRow(", src)
src = re.sub(r"(?<![\w.])db\.QueryContext\(", "s.Query(", src)

io.open(P, "w", encoding="utf-8").write(src)
print("ok: sqlite.go rewritten")
