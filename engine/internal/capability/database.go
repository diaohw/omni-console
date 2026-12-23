package capability

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "gitee.com/chunanyong/dm" // 达梦 DM8 驱动
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// pingCapability 通用「连接测试」能力：通过底层驱动建立连接并 Ping。
type pingCapability struct {
	typ    conn.ConnType
	driver string
	dsn    func(cfg *conn.ConnConfig) string
}

func (p pingCapability) Type() conn.ConnType { return p.typ }

func (p pingCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	db, err := sql.Open(p.driver, p.dsn(cfg))
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return db.PingContext(ctx)
}

func (p pingCapability) Close(_ context.Context, _ string) error { return nil }

func mysqlDSN(cfg *conn.ConnConfig) string {
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s", cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.Database)
}

func pgDSN(cfg *conn.ConnConfig) string {
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s", cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.Database)
}

// dmDSN 达梦连接串：dm://user:pass@host:port?schema=xxx（驱动不做 URL 解码，按原样拼接）。
// 注意不要拿 Database 当模式：达梦的 Database 是库名（如 DAMENG）。
func dmDSN(cfg *conn.ConnConfig) string {
	dsn := fmt.Sprintf("dm://%s:%s@%s:%d", cfg.User, cfg.Password, cfg.Host, cfg.Port)
	if cfg.Schema != "" {
		dsn += "?schema=" + cfg.Schema
	}
	return dsn
}

// clickhouseCapability ClickHouse 连接测试能力。
// clickhouse-go 需要 Options（协议自动探测 / TLS / 超时）而非普通 DSN 字符串，
// 因此直接复用方言的 Open，保证「测试连接」与工作台实际连接参数完全一致。
type clickhouseCapability struct{}

func (clickhouseCapability) Type() conn.ConnType { return conn.TypeClickHouse }

func (clickhouseCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	db, err := (dialect.ClickHouseDialect{}).Open(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return db.PingContext(ctx)
}

func (clickhouseCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterDatabase 注册 MySQL / PostgreSQL / 达梦 / ClickHouse 的连接测试能力。
func RegisterDatabase(r *Registry) {
	r.Register(pingCapability{typ: conn.TypeMySQL, driver: "mysql", dsn: mysqlDSN})
	r.Register(pingCapability{typ: conn.TypePostgres, driver: "pgx", dsn: pgDSN})
	r.Register(pingCapability{typ: conn.TypeDM, driver: "dm", dsn: dmDSN})
	r.Register(clickhouseCapability{})
}
