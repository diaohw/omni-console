package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// 存储切换时的数据迁移策略。
const (
	// CopyModeOverwrite 先用源库数据覆盖目标库的同名业务表。
	CopyModeOverwrite = "overwrite"
	// CopyModeSkip 目标库该表已有数据时整表保留，不写入源库数据。
	CopyModeSkip = "skip"
)

// TableStat 单表迁移/统计结果。
type TableStat struct {
	Table   string `json:"table"`
	Rows    int64  `json:"rows"`    // 源表行数
	Copied  int64  `json:"copied"`  // 实际写入目标库的行数
	Skipped bool   `json:"skipped"` // 目标库已有数据，按 skip 策略保留
}

// CopyReport 一次数据迁移的结果汇总。
type CopyReport struct {
	Mode   string      `json:"mode"`
	Tables []TableStat `json:"tables"`
	Total  int64       `json:"total"`
	At     string      `json:"at"`
}

// copyTableDef 参与迁移的业务表。
//
// 只搬业务数据：session（登录会话）与 safety_token（只读解锁/一次性确认令牌）
// 是短期凭证，跨库搬运既无意义、还会让旧的解锁窗口在新库复活；
// schema_version 由迁移引擎自己维护，不能也不会被复制。
type copyTableDef struct {
	name string
	// cols 需要搬运的列。自增主键（audit.id / ddl_history.id）不在列内，
	// 由目标库重新分配，避免与目标已有行冲突。
	cols []string
	// pk 主键列，用于 skip 策略下的幂等插入；自增表留空。
	pk []string
	// userWhere 统计「用户数据」时的附加条件。
	// 新库打开时会自动写入默认分组，这一行不算用户数据，否则每次切换都会被判成非空库。
	userWhere string
	userArgs  []any
}

// businessTables 按外键依赖顺序排列：被引用者在前（分组 → 连接 → 依赖方）。
var businessTables = []copyTableDef{
	{name: "connection_group",
		cols:      []string{"id", "parent_id", "name", "sort_order", "created_at", "updated_at"},
		pk:        []string{"id"},
		userWhere: "id <> ?",
		userArgs:  []any{DefaultGroupID},
	},
	{name: "connection",
		cols: []string{
			"id", "name", "category", "type", "host", "port", "user", "password_enc",
			"database", "group_id", "group_name", "tags_json", "extra_json",
			"ssh_host", "ssh_port", "ssh_user", "ssh_pass", "ssl_json", "read_only",
			"created_at", "updated_at",
		},
		pk: []string{"id"},
	},
	{name: "db_connection",
		cols: []string{
			"connection_id", "db_type", "host", "port", "user", "password_enc", "database",
			"remember_password", "ssl_json", "http_json", "advanced_json", "created_at", "updated_at",
		},
		pk: []string{"connection_id"},
	},
	{name: "er_layout",
		cols: []string{"conn_id", "schema_name", "layout_json", "updated_at"},
		pk:   []string{"conn_id", "schema_name"},
	},
	{name: "user",
		cols: []string{"id", "username", "password_hash", "role", "is_owner", "created_at"},
		pk:   []string{"id"},
	},
	{name: "user_pref",
		cols: []string{"user_id", "key", "value", "updated_at"},
		pk:   []string{"user_id", "key"},
	},
	{name: "audit", cols: []string{"time", "user", "action", "detail"}},
	{name: "ddl_history", cols: []string{
		"ts", "user", "conn_id", "conn_name", "database_name", "schema_name", "table_name",
		"action", "db_type", "before_json", "after_json", "statements", "result", "duration_ms",
	}},
}

// InspectBusinessTables 统计各业务表在目标库中的行数，用于判断「新库是否为空」。
// 表不存在按 0 处理（Open 已建表，理论上不会出现）。
func InspectBusinessTables(ctx context.Context, s *SQLStore) ([]TableStat, error) {
	out := make([]TableStat, 0, len(businessTables))
	for _, t := range businessTables {
		n, err := countUserRows(ctx, s, t)
		if err != nil {
			return nil, fmt.Errorf("统计表 %s 失败: %w", t.name, err)
		}
		out = append(out, TableStat{Table: t.name, Rows: n})
	}
	return out, nil
}

// HasBusinessData 判断统计结果里是否已有任意业务数据。
func HasBusinessData(stats []TableStat) bool {
	for _, s := range stats {
		if s.Rows > 0 {
			return true
		}
	}
	return false
}

// CopyBusinessData 把 src 的业务数据搬到 dst。
//
// mode:
//   - overwrite（默认）：先清空 dst 同名表，再全量写入；
//   - skip：dst 该表已有数据则整表保留，只搬空表。
//
// 每张表写入后都会用 COUNT(*) 校验，行数不一致即返回错误；
// 调用方据此放弃切换（不写配置、不替换存储），原库保持可用。
func CopyBusinessData(ctx context.Context, dst, src *SQLStore, mode string) (*CopyReport, error) {
	if dst == nil || src == nil {
		return nil, fmt.Errorf("数据迁移需要源存储与目标存储")
	}
	if mode != CopyModeSkip {
		mode = CopyModeOverwrite
	}
	rep := &CopyReport{Mode: mode, At: time.Now().Format(time.RFC3339), Tables: make([]TableStat, 0, len(businessTables))}
	for _, t := range businessTables {
		stat := TableStat{Table: t.name}
		srcRows, err := countUserRows(ctx, src, t)
		if err != nil {
			return nil, fmt.Errorf("统计源表 %s 失败: %w", t.name, err)
		}
		stat.Rows = srcRows
		dstRows, err := countUserRows(ctx, dst, t)
		if err != nil {
			return nil, fmt.Errorf("统计目标表 %s 失败: %w", t.name, err)
		}
		if mode == CopyModeSkip && dstRows > 0 {
			stat.Skipped = true
			rep.Tables = append(rep.Tables, stat)
			continue
		}
		// skip 策略下目标表可能已有「默认分组」这类内置行，插入要幂等；
		// 覆盖策略已经清空全表，普通插入即可。
		idempotent := mode == CopyModeSkip
		if err := copySingleTable(ctx, dst, src, t, mode == CopyModeOverwrite, idempotent); err != nil {
			return nil, err
		}
		if after, err := countRows(ctx, dst, t.name); err != nil {
			return nil, fmt.Errorf("校验目标表 %s 失败: %w", t.name, err)
		} else if srcAll, err := countRows(ctx, src, t.name); err != nil {
			return nil, fmt.Errorf("校验源表 %s 失败: %w", t.name, err)
		} else if after != srcAll {
			return nil, fmt.Errorf("表 %s 校验失败：源 %d 行，目标 %d 行", t.name, srcAll, after)
		}
		stat.Copied = srcRows
		rep.Total += stat.Copied
		rep.Tables = append(rep.Tables, stat)
	}
	return rep, nil
}

// copySingleTable 复制单表数据（一个事务内完成，失败整表回滚）。
//
// idempotent=true 时用幂等插入（SQLite/MySQL 的 IGNORE、PostgreSQL 的 ON CONFLICT DO NOTHING），
// 用于 skip 策略：目标表里已有的行保留，不因为主键重复而整表失败。
func copySingleTable(ctx context.Context, dst, src *SQLStore, t copyTableDef, replace, idempotent bool) error {
	tx, err := dst.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启目标库事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if replace {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+dst.q(t.name)); err != nil {
			return fmt.Errorf("清空目标表 %s 失败: %w", t.name, err)
		}
	}

	sel := "SELECT " + quoteCols(src, t.cols) + " FROM " + src.q(t.name)
	rows, err := src.db.QueryContext(ctx, sel)
	if err != nil {
		return fmt.Errorf("读取源表 %s 失败: %w", t.name, err)
	}
	defer rows.Close()

	holders := strings.TrimSuffix(strings.Repeat("?,", len(t.cols)), ",")
	insert := "INSERT INTO " + dst.q(t.name) + " (" + quoteCols(dst, t.cols) + ") VALUES (" + holders + ")"
	if idempotent && len(t.pk) > 0 {
		insert = dst.ignorePrefix() + " " + dst.q(t.name) + " (" + quoteCols(dst, t.cols) + ") VALUES (" + holders + ") " +
			dst.ignoreTail(t.pk)
		insert = strings.TrimSpace(insert)
	}
	insert = dst.fix(insert)
	stmt, err := tx.PrepareContext(ctx, insert)
	if err != nil {
		return fmt.Errorf("准备写入 %s 失败: %w", t.name, err)
	}
	defer stmt.Close()

	vals := make([]any, len(t.cols))
	ptrs := make([]any, len(t.cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("读取源表 %s 的行失败: %w", t.name, err)
		}
		for i := range vals {
			vals[i] = normalizeValue(vals[i])
		}
		if _, err := stmt.ExecContext(ctx, vals...); err != nil {
			return fmt.Errorf("写入目标表 %s 失败: %w", t.name, err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历源表 %s 失败: %w", t.name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交目标表 %s 失败: %w", t.name, err)
	}
	return nil
}

// quoteCols 按方言引用列名（user / time / key / value 等都是保留字）。
func quoteCols(s *SQLStore, cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = s.q(c)
	}
	return strings.Join(out, ", ")
}

// countRows 统计表行数。
func countRows(ctx context.Context, s *SQLStore, table string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+s.q(table)).Scan(&n)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return n, err
}

// countUserRows 统计「用户数据」行数：排除默认分组这类由引擎自动写入的内置行。
func countUserRows(ctx context.Context, s *SQLStore, t copyTableDef) (int64, error) {
	if t.userWhere == "" {
		return countRows(ctx, s, t.name)
	}
	var n int64
	q := "SELECT COUNT(*) FROM " + s.q(t.name) + " WHERE " + t.userWhere
	err := s.db.QueryRowContext(ctx, s.fix(q), t.userArgs...).Scan(&n)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return n, err
}

// normalizeValue 把各方言驱动返回的列值收敛成可跨库写入的通用类型。
//
// MySQL 驱动把文本列返回为 []byte、PostgreSQL 的布尔返回 bool，
// 直接写进另一个方言的 TEXT/INTEGER 列会类型不匹配。
func normalizeValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(x)
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	default:
		return v
	}
}

// BackupSQLiteFile 用 VACUUM INTO 生成一份一致性快照（WAL 模式下直接复制文件可能不一致）。
// 返回备份文件路径；目标文件不存在时报错，由调用方决定是否忽略。
func BackupSQLiteFile(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("sqlite 路径为空，无法备份")
	}
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	bak := path + ".bak-" + time.Now().Format("20060102-150405")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	// VACUUM INTO 的目标是字符串字面量，按 SQL 规则转义单引号
	if _, err := db.Exec("VACUUM INTO '" + strings.ReplaceAll(bak, "'", "''") + "'"); err != nil {
		return "", fmt.Errorf("备份 SQLite 失败: %w", err)
	}
	return bak, nil
}