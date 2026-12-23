package dialect

import (
	"fmt"

	"omni-console/engine/internal/conn"
)

var registry = map[conn.ConnType]Dialect{}

// Register 注册方言实现，同类型后者覆盖前者。
func Register(d Dialect) {
	registry[d.ID()] = d
}

// Get 按连接类型获取方言。
func Get(t conn.ConnType) (Dialect, bool) {
	d, ok := registry[t]
	return d, ok
}

// MustGet 按连接类型获取方言，未注册时返回错误。
func MustGet(t conn.ConnType) (Dialect, error) {
	d, ok := registry[t]
	if !ok {
		return nil, fmt.Errorf("dialect: 未注册的方言 %q", t)
	}
	return d, nil
}

func init() {
	// MySQL 协议族
	Register(MySQLDialect{})
	// PostgreSQL 协议族
	Register(PostgresDialect{})
	// 达梦（DM8）：语法接近 Oracle，元数据查询复用 PG 骨架
	Register(DMDialect{})
	// ClickHouse：独立协议（clickhouse-go/v2），元数据走 system.* 表
	Register(ClickHouseDialect{})
}
