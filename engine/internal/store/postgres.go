package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib" // PostgreSQL 驱动
)

// OpenPostgres 打开 PostgreSQL 作为元数据存储。
// dsn 形如：host=127.0.0.1 port=5432 user=postgres password=xxx dbname=omni_console sslmode=disable
func OpenPostgres(dsn string) (Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("postgres 存储需要配置 dsn（-store-dsn 或 config.json 的 store.dsn）")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接 PostgreSQL 失败: %w", err)
	}
	// 连接池：元数据读写量小，限制连接数避免占用过多
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)

	s := &SQLStore{db: db, driver: DriverPostgres}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
