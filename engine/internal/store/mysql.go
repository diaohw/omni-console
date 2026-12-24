package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// OpenMySQL 打开 MySQL 作为元数据存储。
// dsn 形如：user:password@tcp(127.0.0.1:3306)/omni_console?charset=utf8mb4&parseTime=true&loc=UTC
//
// 目标库不存在时会自动创建（charset utf8mb4），建库失败再返回明确原因。
func OpenMySQL(dsn string) (Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("mysql 存储需要配置 dsn（store.dsn 或分列连接参数）")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		// 库不存在：先建库再重连，其余错误（网络、认证）直接上报。
		if !isMySQLUnknownDatabase(err) {
			_ = db.Close()
			return nil, fmt.Errorf("连接 MySQL 失败: %w", err)
		}
		_ = db.Close()
		if err := ensureMySQLDatabase(dsn); err != nil {
			return nil, err
		}
		db, err = sql.Open("mysql", dsn)
		if err != nil {
			return nil, err
		}
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("建库后连接 MySQL 失败: %w", err)
		}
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

// isMySQLUnknownDatabase 判断错误是否为「目标库不存在」（ER_BAD_DB_ERROR 1049）。
func isMySQLUnknownDatabase(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1049
	}
	return false
}

// ensureMySQLDatabase 用不带库名的连接创建目标库。
func ensureMySQLDatabase(dsn string) error {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("解析 MySQL 连接串失败: %w", err)
	}
	name := cfg.DBName
	if name == "" {
		return nil
	}
	// 服务级连接不带库名，否则会撞同一个「库不存在」错误。
	cfg.DBName = ""
	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return err
	}
	defer admin.Close()
	if err := admin.Ping(); err != nil {
		return fmt.Errorf("连接 MySQL 服务失败: %w", err)
	}
	stmt := "CREATE DATABASE IF NOT EXISTS " + quoteMySQLIdent(name) +
		" CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"
	if _, err := admin.Exec(stmt); err != nil {
		return fmt.Errorf("数据库 %s 不存在，自动创建失败（请确认账号具备 CREATE 权限，或先手工建库）: %w", name, err)
	}
	return nil
}

// quoteMySQLIdent 用反引号包裹标识符，内部反引号按 MySQL 规则双写转义。
func quoteMySQLIdent(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
