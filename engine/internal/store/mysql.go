package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	_ "github.com/go-sql-driver/mysql" // MySQL 驱动
)

// OpenMySQL 打开 MySQL 作为元数据存储。
// dsn 形如：user:password@tcp(127.0.0.1:3306)/omni_console?charset=utf8mb4&parseTime=true&loc=UTC
func OpenMySQL(dsn string) (Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("mysql 存储需要配置 dsn（store.dsn 或分列连接参数）")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接 MySQL 失败: %w", err)
	}
	// 连接池：元数据读写量小，限制连接数避免占用过多
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)

	s := &SQLStore{db: db, driver: DriverMySQL}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
