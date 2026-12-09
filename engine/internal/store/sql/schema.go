// Package sql 存放元数据库的各方言建表脚本。
//
// 维护约定：
//   - 每个驱动一个 .sql 文件，只放幂等的 CREATE TABLE / CREATE INDEX
//   - 老库补列（ALTER TABLE ... ADD COLUMN）放 Go 里执行并忽略错误，
//     因为 SQLite 不支持 ADD COLUMN IF NOT EXISTS
//   - 新增列时必须同步：sqlite.sql、postgres.sql、mysql.sql + Go 里的 ALTER
package sql

import (
	"embed"
	"fmt"
)

//go:embed *.sql
var files embed.FS

// Load 读取指定驱动的建表脚本。
// driver: sqlite / postgres / mysql
func Load(driver string) (string, error) {
	name := driver
	switch driver {
	case "postgresql":
		name = "postgres"
	case "", "sqlite":
		name = "sqlite"
	}
	b, err := files.ReadFile(name + ".sql")
	if err != nil {
		return "", fmt.Errorf("缺少建表脚本 %s.sql: %w", name, err)
	}
	return string(b), nil
}
