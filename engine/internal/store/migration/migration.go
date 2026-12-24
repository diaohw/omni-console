// Package migration 管理元数据库的结构版本。
//
// 采用 pressly/goose 作为迁移引擎，脚本按方言放在 sql/<dialect>/ 下，
// 通过 //go:embed 打进二进制（运行时不需要附带任何 .sql 文件）。
//
// 版本约定：
//   - 00001_init.sql 即 v1.0，收敛了 v0.8.0 及更早版本靠「CREATE IF NOT EXISTS + 逐条 ALTER」
//     反复补齐之后得到的完整结构；
//   - 之后每一次结构变更新增一个 00002_xxx.sql、00003_xxx.sql……，只放增量语句；
//   - 已经发布的迁移脚本不可再修改（goose 不记录校验和，改了不会被发现，但会让新老库结构分叉）。
//
// 既有数据库（v0.8.0 之前部署、库里已有业务表但没有版本表）通过基线对齐处理：
// 先执行一次历史补偿（补列 / 数据回填），再把版本表标记为基线版本，从下一个版本继续升级。
package migration

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"strings"

	"github.com/pressly/goose/v3"
)

//go:embed all:sql
var embedded embed.FS

// TableName 版本表名。不用 goose 的默认名，避免和业务表语义混淆。
const TableName = "schema_version"

// Baseline 既有数据库对齐到的版本号，对应 00001_init.sql（v1.0）。
const Baseline int64 = 1

// Run 把元数据库结构升级到最新版本。
//
//   - existing 判断库中是否已存在业务表，用于区分「新库」与「既有库」；
//   - compat 是既有库的一次性历史补偿（补列 / 数据回填），仅在基线对齐时执行一次，
//     新库直接执行 00001 得到完整结构，不需要补偿。
func Run(
	ctx context.Context,
	db *sql.DB,
	driver string,
	existing func() (bool, error),
	compat func() error,
) error {
	dialect, dir, err := resolve(driver)
	if err != nil {
		return err
	}
	sub, err := fs.Sub(embedded, "sql/"+dir)
	if err != nil {
		return fmt.Errorf("加载 %s 迁移脚本失败: %w", driver, err)
	}

	goose.SetBaseFS(sub)
	if err := goose.SetDialect(dialect); err != nil {
		return fmt.Errorf("迁移方言 %s 不可用: %w", dialect, err)
	}
	goose.SetTableName(TableName)
	goose.SetVerbose(false)
	// 必须接管 logger：goose 默认 logger 的 Fatalf 会直接结束进程，
	// 迁移失败应当以 error 返回给启动流程，而不是静默退出。
	goose.SetLogger(migrationLogger{})

	// EnsureDBVersion 在首次调用时创建版本表，并返回当前版本（0 表示尚未应用任何迁移）。
	current, err := goose.EnsureDBVersionContext(ctx, db)
	if err != nil {
		return fmt.Errorf("初始化版本表失败: %w", err)
	}

	if current == 0 {
		has, err := existing()
		if err != nil {
			return fmt.Errorf("探测既有数据库失败: %w", err)
		}
		if has {
			if compat != nil {
				if err := compat(); err != nil {
					return fmt.Errorf("既有数据库兼容处理失败: %w", err)
				}
			}
			if _, err := db.ExecContext(ctx, baselineSQL(dialect), Baseline); err != nil {
				return fmt.Errorf("写入基线版本失败: %w", err)
			}
			log.Printf("[migrate] 检测到既有数据库，已对齐到基线版本 v%d", Baseline)
		}
	}

	if err := goose.UpContext(ctx, db, "."); err != nil {
		return fmt.Errorf("执行数据库迁移失败: %w", err)
	}
	return nil
}

// Version 返回当前已应用的最新版本号（0 表示空库或未迁移）。
func Version(ctx context.Context, db *sql.DB, driver string) (int64, error) {
	dialect, dir, err := resolve(driver)
	if err != nil {
		return 0, err
	}
	sub, err := fs.Sub(embedded, "sql/"+dir)
	if err != nil {
		return 0, err
	}
	goose.SetBaseFS(sub)
	if err := goose.SetDialect(dialect); err != nil {
		return 0, err
	}
	goose.SetTableName(TableName)
	return goose.GetDBVersionContext(ctx, db)
}

// resolve 把存储驱动映射为 goose 方言名与脚本子目录。
func resolve(driver string) (dialect, dir string, err error) {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "", "sqlite":
		return "sqlite3", "sqlite", nil
	case "postgres", "postgresql":
		return "postgres", "postgres", nil
	case "mysql", "mariadb":
		return "mysql", "mysql", nil
	default:
		return "", "", fmt.Errorf("不支持的存储驱动: %s（可选 sqlite / postgres / mysql）", driver)
	}
}

// baselineSQL 构造写入基线版本记录（is_applied 用各库通用的 1 / true）。
func baselineSQL(dialect string) string {
	if dialect == "postgres" {
		return "INSERT INTO " + TableName + " (version_id, is_applied) VALUES ($1, true)"
	}
	return "INSERT INTO " + TableName + " (version_id, is_applied) VALUES (?, 1)"
}

// migrationLogger 把 goose 的输出接到标准日志，且拒绝 Fatalf 直接退出进程。
type migrationLogger struct{}

func (migrationLogger) Printf(format string, v ...any) {
	log.Printf("[migrate] "+format, v...)
}

func (migrationLogger) Fatalf(format string, v ...any) {
	log.Printf("[migrate] 错误: "+format, v...)
}
