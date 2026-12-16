package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Probe 测试存储连接是否可用（不改动任何数据）。
// 返回一句可展示的描述与错误。
func Probe(driver, dsn string) (string, error) {
	switch driver {
	case "", "sqlite":
		path := strings.TrimSpace(dsn)
		if path == "" {
			path = DefaultProbeSQLitePath()
		}
		dir := filepath.Dir(path)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", fmt.Errorf("目录不可创建: %w", err)
			}
		}
		db, err := sql.Open("sqlite", path)
		if err != nil {
			return "", err
		}
		defer db.Close()
		if err := db.Ping(); err != nil {
			return "", err
		}
		fi, statErr := os.Stat(path)
		size := int64(0)
		if statErr == nil {
			size = fi.Size()
		}
		return fmt.Sprintf("SQLite 可用 · %s · %.1f KB", path, float64(size)/1024), nil

	case "postgres", "postgresql":
		if strings.TrimSpace(dsn) == "" {
			return "", fmt.Errorf("缺少连接串")
		}
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			return "", err
		}
		defer db.Close()
		db.SetConnMaxLifetime(5 * time.Second)
		if err := db.Ping(); err != nil {
			return "", err
		}
		var ver, cur string
		_ = db.QueryRow("SELECT version()").Scan(&ver)
		_ = db.QueryRow("SELECT current_database()").Scan(&cur)
		return fmt.Sprintf("PostgreSQL 可用 · 当前库 %s · %s", cur, shortVersion(ver)), nil

	case "mysql", "mariadb":
		if strings.TrimSpace(dsn) == "" {
			return "", fmt.Errorf("缺少连接串")
		}
		db, err := sql.Open("mysql", dsn)
		if err != nil {
			return "", err
		}
		defer db.Close()
		db.SetConnMaxLifetime(5 * time.Second)
		if err := db.Ping(); err != nil {
			return "", err
		}
		var ver, cur string
		_ = db.QueryRow("SELECT VERSION()").Scan(&ver)
		_ = db.QueryRow("SELECT DATABASE()").Scan(&cur)
		return fmt.Sprintf("MySQL 可用 · 当前库 %s · %s", cur, shortVersion(ver)), nil

	default:
		return "", fmt.Errorf("不支持的驱动: %s", driver)
	}
}

// DefaultProbeSQLitePath 测试时未填路径的兜底位置。
func DefaultProbeSQLitePath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return "omni-console.db"
	}
	return filepath.Join(dir, "omni-console", "omni-console.db")
}

func shortVersion(v string) string {
	if i := strings.Index(v, " on "); i > 0 {
		return v[:i]
	}
	if len(v) > 60 {
		return v[:60]
	}
	return v
}
