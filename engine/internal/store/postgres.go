package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// OpenPostgres 打开 PostgreSQL 作为元数据存储。
// dsn 形如：host=127.0.0.1 port=5432 user=postgres password=xxx dbname=omni_console sslmode=disable
//
// 目标库不存在时会自动创建（需要账号具备 CREATEDB 权限），建库失败再返回明确原因。
func OpenPostgres(dsn string) (Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("postgres 存储需要配置 dsn（-store-dsn 或 config.json 的 store.dsn）")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		// 库不存在：先建库再重连，其余错误（网络、认证）直接上报。
		if !isPostgresUnknownDatabase(err) {
			_ = db.Close()
			return nil, fmt.Errorf("连接 PostgreSQL 失败: %w", err)
		}
		_ = db.Close()
		if err := ensurePostgresDatabase(dsn); err != nil {
			return nil, err
		}
		db, err = sql.Open("pgx", dsn)
		if err != nil {
			return nil, err
		}
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("建库后连接 PostgreSQL 失败: %w", err)
		}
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

// isPostgresUnknownDatabase 判断错误是否为「目标库不存在」（SQLSTATE 3D000）。
func isPostgresUnknownDatabase(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code == "3D000"
	}
	return false
}

// ensurePostgresDatabase 连到维护库（postgres）后创建目标库。
//
// PostgreSQL 的 CREATE DATABASE 不能带 IF NOT EXISTS、不能放在事务里，
// 也不支持参数占位符，因此库名必须按标识符规则严格转义。
func ensurePostgresDatabase(dsn string) error {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("解析 PostgreSQL 连接串失败: %w", err)
	}
	name := cfg.Database
	if name == "" {
		return nil
	}
	// 切换到维护库，避免用同一个「库不存在」的配置再连一次。
	cfg.Database = "postgres"
	admin := stdlib.OpenDB(*cfg)
	defer admin.Close()
	if err := admin.Ping(); err != nil {
		return fmt.Errorf("连接 PostgreSQL 维护库（postgres）失败: %w", err)
	}
	stmt := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(stmt); err != nil {
		// 42P04 duplicate_database：并发下另一个实例已经建好了，视为成功。
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "42P04" {
			return nil
		}
		if errors.As(err, &pe) && pe.Code == "42501" {
			return fmt.Errorf("数据库 %s 不存在，且当前账号没有创建权限（CREATEDB）。请先用具备权限的账号手工建库，或用 OMNI_STORE_USER 指定有权限的账号", name)
		}
		return fmt.Errorf("数据库 %s 不存在，自动创建失败（请确认账号具备 CREATEDB 权限，或先手工建库）: %w", name, err)
	}
	return nil
}
