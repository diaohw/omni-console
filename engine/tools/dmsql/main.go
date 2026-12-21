// Command dmsql 是一个极简的达梦 SQL 执行器，给本地联调灌数据、跑脚本用。
//
// 它走产品同一条连接链路（dialect.DMDialect.Open → DM 驱动），
// 因此在 Windows/WSL 上都能用，不依赖容器里的 disql 交互终端。
//
// 用法：
//
//	go run ./tools/dmsql -file ../../deploy/dev-services/dm8-seed.sql
//	go run ./tools/dmsql -e "select count(*) from OMNI.T_USER"
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

func main() {
	host := flag.String("host", "127.0.0.1", "达梦主机")
	port := flag.Int("port", 5236, "达梦端口")
	user := flag.String("user", "SYSDBA", "用户名")
	pass := flag.String("pass", "SYSDBA001", "密码")
	schema := flag.String("schema", "", "会话默认模式")
	file := flag.String("file", "", "要执行的 .sql 文件（按 ; 切分语句）")
	sqlText := flag.String("e", "", "直接执行一条 SQL 并打印结果")
	flag.Parse()

	cfg := &conn.ConnConfig{
		Type: conn.TypeDM, Host: *host, Port: *port,
		User: *user, Password: *pass, Schema: *schema,
	}
	db, err := (dialect.DMDialect{}).Open(cfg)
	if err != nil {
		fatal("打开连接", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		fatal("连接达梦", err)
	}

	switch {
	case *file != "":
		raw, err := os.ReadFile(*file)
		if err != nil {
			fatal("读取脚本", err)
		}
		stmts := splitStatements(string(raw))
		for i, stmt := range stmts {
			if isQuery(stmt) {
				if err := printQuery(ctx, db, stmt); err != nil {
					fatal(fmt.Sprintf("第 %d 条语句失败: %s", i+1, head(stmt)), err)
				}
				fmt.Printf("[%d/%d] OK  %s\n", i+1, len(stmts), head(stmt))
				continue
			}
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				fatal(fmt.Sprintf("第 %d 条语句失败: %s", i+1, head(stmt)), err)
			}
			fmt.Printf("[%d/%d] OK  %s\n", i+1, len(stmts), head(stmt))
		}
		fmt.Printf("共执行 %d 条语句\n", len(stmts))
	case *sqlText != "":
		if err := printQuery(ctx, db, *sqlText); err != nil {
			fatal("执行查询", err)
		}
	default:
		fmt.Println("用法：dmsql -file xxx.sql 或 dmsql -e \"select ...\"")
	}
}

// isQuery 判断语句是否为查询（用于选择 Query 还是 Exec）。
func isQuery(stmt string) bool {
	s := strings.ToUpper(strings.TrimSpace(stmt))
	return strings.HasPrefix(s, "SELECT") || strings.HasPrefix(s, "WITH") || strings.HasPrefix(s, "SHOW")
}

// printQuery 执行查询并按 " | " 分隔打印结果集。
func printQuery(ctx context.Context, db *sql.DB, stmt string) error {
	rows, err := db.QueryContext(ctx, stmt)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	fmt.Println(strings.Join(cols, " | "))
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		cells := make([]string, len(vals))
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				cells[i] = string(b)
				continue
			}
			cells[i] = fmt.Sprint(v)
		}
		fmt.Println(strings.Join(cells, " | "))
	}
	return rows.Err()
}

// splitStatements 按行切分 SQL 脚本：跳过空行与 -- 注释行，语句以 ; 结尾。
func splitStatements(src string) []string {
	var out []string
	var buf strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "--") {
			continue
		}
		buf.WriteString(line)
		buf.WriteByte('\n')
		if strings.HasSuffix(t, ";") {
			stmt := strings.TrimSpace(buf.String())
			stmt = strings.TrimSpace(strings.TrimSuffix(stmt, ";"))
			if stmt != "" {
				out = append(out, stmt)
			}
			buf.Reset()
		}
	}
	if rest := strings.TrimSpace(buf.String()); rest != "" {
		out = append(out, rest)
	}
	return out
}

// head 取语句首行摘要，便于日志定位。
func head(stmt string) string {
	if i := strings.IndexByte(stmt, '\n'); i >= 0 {
		stmt = stmt[:i]
	}
	if len(stmt) > 80 {
		stmt = stmt[:80] + "…"
	}
	return stmt
}

func fatal(what string, err error) {
	fmt.Fprintf(os.Stderr, "%s失败: %v\n", what, err)
	os.Exit(1)
}
