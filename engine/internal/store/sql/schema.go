// Package sql 提供元数据库各方言建表脚本。
//
// 脚本源文件放在仓库根 data/sql/ 下。因为 data/ 位于 Go 模块（engine/）之外，
// //go:embed 只能嵌入包目录内的文件，所以这里用 go generate 把它们生成为本包的
// sql_data.go，随二进制一起编译，运行时不再读磁盘。改完脚本后执行：
//
//	cd engine
//	go generate ./internal/store/sql
//
// 维护约定：
//   - 每个驱动一个 .sql 文件，只放幂等的 CREATE TABLE / CREATE INDEX
//   - 老库补列（ALTER TABLE ... ADD COLUMN）放 Go 里执行并忽略错误，
//     因为 SQLite 不支持 ADD COLUMN IF NOT EXISTS
//   - 新增列时同步 data/sql 下的 sqlite.sql、postgres.sql、mysql.sql，再重新 generate
package sql

import "fmt"

//go:generate go run ./gen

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
	ddl, ok := schemaFiles[name]
	if !ok {
		return "", fmt.Errorf("缺少建表脚本 %s.sql", name)
	}
	return ddl, nil
}
