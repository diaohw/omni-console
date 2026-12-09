package dialect

import (
	"context"
	"database/sql"

	"omni-console/engine/internal/conn"
)

// DMDialect 达梦数据库（DM8）。
//
// 达梦在协议层与 PostgreSQL 兼容（走 pgx 驱动），语法上接近 Oracle：
//   - 标识符用双引号
//   - 分页 LIMIT <行数> OFFSET <偏移>
//   - 系统视图为 ALL_TABLES / ALL_TAB_COLUMNS / USER_* 等
//
// 这里嵌入 PostgresDialect 复用其元数据查询骨架，并覆盖差异点。
// 若后续发现达梦的 information_schema 支持不足，可在此文件内替换为
// Oracle 风格的系统视图查询，不影响其它方言。
type DMDialect struct {
	PostgresDialect
}

// ID 返回达梦的方言标识。
func (DMDialect) ID() conn.ConnType { return conn.TypeDM }

// EscapeIdent 达梦使用双引号引用标识符（与 PostgreSQL 一致）。
func (DMDialect) EscapeIdent(name string) string { return quoteIdent(name, `"`) }

// Paginate 达梦支持 LIMIT ... OFFSET ... 语法。
func (DMDialect) Paginate(query string, offset, limit int) string {
	return limitOffset(query, offset, limit)
}

// Schemas 达梦没有 PostgreSQL 的 schema 概念，返回空列表（前端会回退到库级浏览）。
func (d DMDialect) Schemas(ctx context.Context, db *sql.DB) ([]string, error) {
	return []string{}, nil
}
