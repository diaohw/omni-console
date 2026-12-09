# -*- coding: utf-8 -*-
"""sqlite.go 改为从 sql/*.sql 加载建表脚本。"""
import io
import re

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P, encoding="utf-8").read()

# 1) SQLite migrate：删除内嵌 const ddl，改为加载
i = s.index("func (s *SQLStore) migrate() error {")
start = s.index("const ddl = `", i)
end = s.index("if _, err := s.Exec(ddl); err != nil {", i)
s = s[:start] + '''ddl, err := storesql.Load(s.driver)
	if err != nil {
		return err
	}
	''' + s[end:]

s = s.replace(
    """	ddl, err := storesql.Load(s.driver)
	if err != nil {
		return err
	}
	if _, err := s.Exec(ddl); err != nil {
		return err
	}""",
    """	ddl, err := storesql.Load(s.driver)
	if err != nil {
		return err
	}
	if _, err := s.Exec(ddl); err != nil {
		return err
	}""",
    1,
)

# 2) PG migratePostgres：同样
i2 = s.index("func (s *SQLStore) migratePostgres() error {")
start2 = s.index("const ddl = `", i2)
end2 = s.index("if _, err := s.Exec(ddl); err != nil {", i2)
s = s[:start2] + '''ddl, err := storesql.Load("postgres")
	if err != nil {
		return err
	}
	''' + s[end2:]

# 3) import
s = s.replace(
    '\t_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO',
    '\tstoresql "omni-console/engine/internal/store/sql"\n\n'
    '\t_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO',
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
