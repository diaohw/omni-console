package dialect

import (
	"database/sql"
	"fmt"
)

// ---- 各数据库实现共用的构造/扫描工具 ----

// quoteIdent 用指定的引用字符包裹标识符。
//   - MySQL 协议族：反引号
//   - PostgreSQL / 达梦：双引号
func quoteIdent(name, quote string) string {
	return quote + name + quote
}

// limitOffset 生成 "LIMIT <行数> OFFSET <偏移>"（PostgreSQL / 达梦 / 新式 MySQL）。
func limitOffset(query string, offset, limit int) string {
	return fmt.Sprintf("%s LIMIT %d OFFSET %d", query, limit, offset)
}

// commaLimit 生成 "LIMIT <偏移>, <行数>"（MySQL 传统语法）。
func commaLimit(query string, offset, limit int) string {
	return fmt.Sprintf("%s LIMIT %d, %d", query, offset, limit)
}

// scanStrings 把单列字符串结果集扫描为 []string。
func scanStrings(rows *sql.Rows) ([]string, error) {
	out := make([]string, 0, 16)
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// queryStrings 执行查询并把首列收集为字符串切片。
func queryStrings(db *sql.DB, query string, args ...any) ([]string, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanStrings(rows)
}
