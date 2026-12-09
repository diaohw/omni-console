# -*- coding: utf-8 -*-
"""把内嵌在 sqlite.go 里的两份 DDL 抽成独立 SQL 文件，并改用 go:embed 加载。"""
import io
import os
import re

SRC = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
DIR = r"E:\Workspace\omni-console\engine\internal\store\sql"
s = io.open(SRC, encoding="utf-8").read()

os.makedirs(DIR, exist_ok=True)


def grab(anchor: str, next_marker: str) -> str:
    i = s.index(anchor)
    i = s.index("const ddl = `", i) + len("const ddl = `")
    j = s.index("`", i)
    return s[i:j].strip() + "\n"


sqlite_ddl = grab("func (s *SQLStore) migrate() error {", "if _, err := s.Exec(ddl)")
pg_ddl = grab("func (s *SQLStore) migratePostgres() error {", "if _, err := s.Exec(ddl)")

HEADER = """-- ============================================================
-- Omni Console 元数据库结构（{name}）
-- 由 engine/internal/store/schema 通过 go:embed 加载
--
-- 约束：
--   1. 只放 CREATE TABLE / CREATE INDEX，必须幂等（IF NOT EXISTS）
--   2. 列变更（老库补列）请放在 Go 的 migrate 里执行，避免方言差异
--   3. 所有语句用分号结尾，按顺序执行
-- ============================================================

"""

io.open(os.path.join(DIR, "sqlite.sql"), "w", encoding="utf-8", newline="\n").write(
    HEADER.format(name="SQLite") + sqlite_ddl
)
io.open(os.path.join(DIR, "postgres.sql"), "w", encoding="utf-8", newline="\n").write(
    HEADER.format(name="PostgreSQL") + pg_ddl
)

# MySQL 预留：结构同 SQLite，仅 AUTOINCREMENT 换 AUTO_INCREMENT
mysql_ddl = sqlite_ddl.replace("INTEGER PRIMARY KEY AUTOINCREMENT", "BIGINT AUTO_INCREMENT PRIMARY KEY")
io.open(os.path.join(DIR, "mysql.sql"), "w", encoding="utf-8", newline="\n").write(
    HEADER.format(name="MySQL（预留，元数据库暂未启用）") + mysql_ddl
)

print("sqlite", len(sqlite_ddl), "postgres", len(pg_ddl))
