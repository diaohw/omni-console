# -*- coding: utf-8 -*-
"""让 MySQL / PostgreSQL 方言复用 base.go 的共用工具。"""
import io

# MySQL
P1 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s = io.open(P1, encoding="utf-8").read()
s = s.replace(
    """func (MySQLDialect) Paginate(query string, offset, limit int) string {
	return fmt.Sprintf("%s LIMIT %d, %d", query, offset, limit)
}""",
    """func (MySQLDialect) Paginate(query string, offset, limit int) string {
	return commaLimit(query, offset, limit)
}""",
)
s = s.replace(
    """func (MySQLDialect) EscapeIdent(name string) string {
	return "`" + name + "`"
}""",
    """func (MySQLDialect) EscapeIdent(name string) string {
	return quoteIdent(name, "`")
}""",
)
io.open(P1, "w", encoding="utf-8").write(s)

# PostgreSQL
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\postgres.go"
s = io.open(P2, encoding="utf-8").read()
s = s.replace(
    """func (PostgresDialect) Paginate(query string, offset, limit int) string {
	// 注意顺序：LIMIT <行数> OFFSET <偏移>（之前误传成 LIMIT offset，导致首屏 0 行）
	return fmt.Sprintf("%s LIMIT %d OFFSET %d", query, limit, offset)
}""",
    """func (PostgresDialect) Paginate(query string, offset, limit int) string {
	// 注意顺序：LIMIT <行数> OFFSET <偏移>
	return limitOffset(query, offset, limit)
}""",
)
s = s.replace(
    """func (PostgresDialect) EscapeIdent(name string) string {
	return `"` + name + `"`
}""",
    """func (PostgresDialect) EscapeIdent(name string) string {
	return quoteIdent(name, `"`)
}""",
)
io.open(P2, "w", encoding="utf-8").write(s)

print("ok")
