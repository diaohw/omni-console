package capability

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"omni-console/engine/internal/conn"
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

// RegisterDatabase 注册 MySQL / PostgreSQL 的连接测试能力。
func RegisterDatabase(r *Registry) {
	r.Register(pingCapability{typ: conn.TypeMySQL, driver: "mysql", dsn: mysqlDSN})
	r.Register(pingCapability{typ: conn.TypePostgres, driver: "pgx", dsn: pgDSN})
}
