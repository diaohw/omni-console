package dialect

import (
	"context"
	"database/sql"
	"time"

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

// Stats 达梦不做继承来的 PostgreSQL 统计。
//
// PostgresDialect.Stats 通篇是 pg_* 系统视图（pg_database_size / pg_stat_activity / pg_stat_statements），
// 在达梦上一条都不存在，继承下来必然 500。达梦这边的容量统计要换成
// DBA_TABLES / DBA_SEGMENTS 一类的视图，得在真实实例上验证后再补；
// 在此之前只探测版本，失败就留空，保证「统计不可用」不会变成一条报错。
func (d DMDialect) Stats(ctx context.Context, db *sql.DB, _ *conn.ConnConfig) (*ServerInfo, error) {
	out := &ServerInfo{Databases: []DatabaseStat{}}
	// 单次探测给 3s 上限：目标库不按 PG 协议应答时，pgx 会一直等握手
	// （实测挂满 20s），而这条查询只是锦上添花，不该拖住概览。
	qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = db.QueryRowContext(qctx, "SELECT SVR_VERSION FROM V$INSTANCE").Scan(&out.Version)
	return out, nil
}
