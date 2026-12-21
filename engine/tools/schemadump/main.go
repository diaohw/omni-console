// Command schemadump 导出元数据库（omni_console）的表结构到 schema.sql。
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	dsn := flag.String("dsn", "", "元数据库连接串（留空用默认本地配置）")
	out := flag.String("out", filepath.Join("data", "schema", "omni_console.sql"), "输出文件（相对当前目录；data/schema 已被 gitignore，属于生成物）")
	flag.Parse()

	if *dsn == "" {
		*dsn = "host=127.0.0.1 port=5432 user=postgres password=postgres dbname=omni_console sslmode=disable"
	}

	db, err := sql.Open("pgx", *dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := db.Ping(); err != nil {
		log.Fatalf("连接失败: %v", err)
	}

	tables, err := listTables(db)
	if err != nil {
		log.Fatal(err)
	}

	var b strings.Builder
	b.WriteString("-- ============================================================\n")
	b.WriteString("-- omni_console schema dump (元数据库)\n")
	b.WriteString("-- ============================================================\n\n")

	for _, t := range tables {
		fmt.Fprintf(&b, "-- ---------- %s ----------\n", t)
		ddl, err := tableDDL(db, t)
		if err != nil {
			fmt.Fprintf(&b, "-- ERROR: %v\n\n", err)
			continue
		}
		b.WriteString(ddl)
		b.WriteString("\n\n")

		if idx, err := indexDDL(db, t); err == nil && idx != "" {
			b.WriteString(idx)
			b.WriteString("\n\n")
		}
	}

	if dir := filepath.Dir(*out); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.WriteFile(*out, []byte(b.String()), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("已导出 %d 张表 -> %s (%d 字节)\n", len(tables), *out, b.Len())
}


// tableComments 元数据库表的用途说明。
var tableComments = map[string]string{
	"audit":            "操作审计日志：登录、DDL 等动作留痕",
	"connection":       "连接配置：左侧树的数据源（数据库 / 中间件 / NoSQL）",
	"connection_group": "连接分组：左侧树的文件夹层级",
	"db_connection":    "数据库连接专属参数：1:1 关联 connection.id",
	"ddl_history":      "表结构变更历史：记录变更前后快照与实际执行的 SQL",
	"user":             "登录用户（cluster 模式启用鉴权时使用）",
}

// columnComments 按「表.字段」给字段加说明。
var columnComments = map[string]string{
	// audit
	"audit.id":     "自增主键",
	"audit.time":   "操作时间（unix 秒）",
	"audit.user":   "操作者：cluster 模式为登录用户，否则为 local",
	"audit.action": "动作类型：login / login_failed / logout / ddl",
	"audit.detail": "详情：DDL 存 SQL，登录存用户名",

	// connection
	"connection.id":           "连接 ID（32 位 hex，稳定主键）",
	"connection.name":         "显示名称",
	"connection.category":     "分类：database / middleware / nosql 等",
	"connection.type":         "类型：mysql / postgresql / dm / redis / mongodb …",
	"connection.host":         "主机",
	"connection.port":         "端口",
	"connection.user":         "登录用户名",
	"connection.password_enc": "加密后的密码",
	"connection.database":     "默认库名",
	"connection.group_id":     "所属分组 ID",
	"connection.group_name":   "所属分组名（冗余，避免连表）",
	"connection.tags_json":    "标签数组（JSON）",
	"connection.extra_json":   "扩展参数（JSON）",
	"connection.ssh_host":     "SSH 隧道主机",
	"connection.ssh_port":     "SSH 隧道端口",
	"connection.ssh_user":     "SSH 隧道用户",
	"connection.ssh_pass":     "SSH 隧道密码（加密）",
	"connection.created_at":   "创建时间",
	"connection.updated_at":   "更新时间",

	// connection_group
	"connection_group.id":         "分组 ID",
	"connection_group.parent_id":  "父分组 ID（空 = 根级，支持多层嵌套）",
	"connection_group.name":       "分组名",
	"connection_group.sort_order": "同级排序号（小的在前，拖拽排序写入）",
	"connection_group.created_at": "创建时间",
	"connection_group.updated_at": "更新时间",

	// db_connection
	"db_connection.connection_id":     "关联 connection.id",
	"db_connection.db_type":           "数据库类型（冗余，便于独立查询）",
	"db_connection.host":              "主机",
	"db_connection.port":              "端口",
	"db_connection.user":              "登录用户名",
	"db_connection.password_enc":      "加密后的密码",
	"db_connection.database":          "数据库名",
	"db_connection.remember_password": "是否记住密码（1/0）",
	"db_connection.ssl_json":          "SSL 配置（JSON）",
	"db_connection.http_json":         "HTTP 代理 / 超时配置（JSON）",
	"db_connection.advanced_json":     "高级参数（JSON）",
	"db_connection.created_at":        "创建时间",
	"db_connection.updated_at":        "更新时间",
	"db_connection.read_only":         "只读连接（1 = 拒绝一切写操作）",

	// ddl_history
	"ddl_history.id":            "自增主键",
	"ddl_history.ts":            "变更时间（unix 秒）",
	"ddl_history.user":          "操作者",
	"ddl_history.conn_id":       "连接 ID（不含库名）",
	"ddl_history.conn_name":     "当时的连接名快照",
	"ddl_history.schema_name":   "模式名（PG 的 public / MySQL 为库名）",
	"ddl_history.table_name":    "表名",
	"ddl_history.action":        "动作：create / alter",
	"ddl_history.before_ddl":    "[已废弃] 旧版存变更前的 DDL 文本，改用 before_json",
	"ddl_history.statements":    "本次实际执行的 SQL（多条以 ; 换行分隔）",
	"ddl_history.duration_ms":   "执行耗时（毫秒）",
	"ddl_history.database_name": "目标库名（PG 一个连接下有多库）",
	"ddl_history.result":        "执行结果：ok 或失败原因",
	"ddl_history.db_type":       "数据库类型：mysql / postgresql / dm",
	"ddl_history.before_json":   "变更前的表结构快照（TableDefinition JSON）",
	"ddl_history.after_json":    "变更后的表结构快照（仅成功时采集）",

	// user
	"user.id":            "用户 ID",
	"user.username":      "登录名（唯一）",
	"user.password_hash": "密码哈希（bcrypt）",
	"user.role":          "角色：admin / user",
	"user.created_at":    "创建时间（unix 秒）",
}

func listTables(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`
SELECT table_name FROM information_schema.tables
WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
ORDER BY table_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func tableDDL(db *sql.DB, table string) (string, error) {
	rows, err := db.Query(`
SELECT c.column_name,
       c.data_type,
       c.character_maximum_length,
       c.is_nullable,
       COALESCE(c.column_default, ''),
       COALESCE(col_description(cl.oid, a.attnum), '')
FROM information_schema.columns c
JOIN pg_class cl ON cl.relname = c.table_name
JOIN pg_namespace n ON n.oid = cl.relnamespace AND n.nspname = c.table_schema
JOIN pg_attribute a ON a.attrelid = cl.oid AND a.attname = c.column_name
WHERE c.table_schema = 'public' AND c.table_name = $1
ORDER BY c.ordinal_position`, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var defs, comments []string
	var pks []string
	for rows.Next() {
		var name, typ, nullable, def, comment string
		var maxLen sql.NullInt64
		if err := rows.Scan(&name, &typ, &maxLen, &nullable, &def, &comment); err != nil {
			return "", err
		}

		short := shortType(typ)
		colType := short
		if maxLen.Valid && lengthOK(short) {
			colType = fmt.Sprintf("%s(%d)", short, maxLen.Int64)
		}

		line := fmt.Sprintf("  %-16s %s", quote(name), colType)
		if nullable == "NO" {
			line += " NOT NULL"
		}
		if def != "" {
			line += " DEFAULT " + def
		}
		defs = append(defs, line)

		if strings.Contains(def, "nextval(") {
			pks = append(pks, quote(name))
		}
		// 优先用内置说明，其次是数据库里已有的注释
		desc := columnComments[table+"."+name]
		if desc == "" {
			desc = comment
		}
		if desc != "" {
			comments = append(comments, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;",
				quote(table), quote(name), quoteStr(desc)))
		}
	}

	// 主键（不依赖 default，单独查）
	if rows, err := db.Query(`
SELECT a.attname FROM pg_constraint con
JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = ANY(con.conkey)
WHERE con.contype = 'p' AND con.conrelid = $1::regclass
ORDER BY a.attnum`, "public."+table); err == nil {
		var pkCols []string
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			pkCols = append(pkCols, quote(n))
		}
		rows.Close()
		if len(pkCols) > 0 {
			defs = append(defs, "  PRIMARY KEY ("+strings.Join(pkCols, ", ")+")")
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s (\n%s\n);\n", quote(table), strings.Join(defs, ",\n"))
	if c, ok := tableComments[table]; ok {
		fmt.Fprintf(&b, "COMMENT ON TABLE %s IS %s;\n", quote(table), quoteStr(c))
	}
	for _, c := range comments {
		b.WriteString(c + "\n")
	}
	_ = pks
	return b.String(), nil
}

func indexDDL(db *sql.DB, table string) (string, error) {
	rows, err := db.Query(`
SELECT indexdef FROM pg_indexes
WHERE schemaname = 'public' AND tablename = $1 AND indexname NOT LIKE '%_pkey'
ORDER BY indexname`, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return "", err
		}
		out = append(out, d+";")
	}
	return strings.Join(out, "\n"), rows.Err()
}

func shortType(t string) string {
	switch t {
	case "character varying":
		return "varchar"
	case "character":
		return "char"
	case "integer":
		return "int"
	case "timestamp without time zone":
		return "timestamp"
	case "timestamp with time zone":
		return "timestamptz"
	}
	return t
}

func lengthOK(t string) bool {
	switch t {
	case "varchar", "char":
		return true
	}
	return false
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func quoteStr(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
