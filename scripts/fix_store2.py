# -*- coding: utf-8 -*-
"""修复 SQLStore 通用化后的编译问题。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
src = io.open(P, encoding="utf-8").read()

# 1) 辅助方法内部误改成递归 -> 改回 s.db.X
src = src.replace("return s.Query(s.fix(q), args...)", "return s.db.Query(s.fix(q), args...)")
src = src.replace("return s.QueryRow(s.fix(q), args...)", "return s.db.QueryRow(s.fix(q), args...)")
src = src.replace("return s.Exec(s.fix(q), args...)", "return s.db.Exec(s.fix(q), args...)")

# 2) OpenSQLite 返回类型
src = src.replace(
    "func OpenSQLite(path string) (*SQLiteStore, error) {",
    "func OpenSQLite(path string) (*SQLStore, error) {",
)

# 3) 两个迁移函数改为方法
src = src.replace(
    "func ensureDefaultGroup(db *sql.DB) error {",
    "func (s *SQLStore) ensureDefaultGroup() error {",
)
src = src.replace(
    "func migrateGroupTree(db *sql.DB) error {",
    "func (s *SQLStore) migrateGroupTree() error {",
)
src = src.replace(
    "if err := migrateGroupTree(db); err != nil {",
    "if err := s.migrateGroupTree(); err != nil {",
)
src = src.replace(
    "if err := ensureDefaultGroup(db); err != nil {",
    "if err := s.ensureDefaultGroup(); err != nil {",
)

# 4) migrateGroupTree 内 db.QueryRow -> s.QueryRow
src = src.replace(
    "err := db.QueryRow(\"SELECT sql FROM sqlite_master",
    "err := s.QueryRow(\"SELECT sql FROM sqlite_master",
)

io.open(P, "w", encoding="utf-8").write(src)
print("ok: fixed")
