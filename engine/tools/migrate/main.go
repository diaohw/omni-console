// migrate 把 SQLite 元数据迁移到 PostgreSQL。
//
//	go run ./tools/migrate -from "C:\...\omni-console.db" -to "host=... dbname=omni_console sslmode=disable"
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

func main() {
	from := flag.String("from", "", "SQLite 数据文件路径")
	to := flag.String("to", "", "PostgreSQL 连接串")
	flag.Parse()
	if *from == "" || *to == "" {
		log.Fatal("需要 -from 与 -to")
	}

	src, err := sql.Open("sqlite", *from)
	if err != nil {
		log.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer src.Close()

	dst, err := sql.Open("pgx", *to)
	if err != nil {
		log.Fatalf("打开 PostgreSQL 失败: %v", err)
	}
	defer dst.Close()
	if err := dst.Ping(); err != nil {
		log.Fatalf("连接 PostgreSQL 失败: %v", err)
	}

	// 顺序：先分组，再连接，最后数据库扩展
	for _, t := range []string{"connection_group", "connection", "db_connection", "audit"} {
		n, err := copyTable(src, dst, t)
		if err != nil {
			log.Printf("[%s] 跳过: %v", t, err)
			continue
		}
		log.Printf("[%s] 已迁移 %d 行", t, n)
	}
	log.Println("迁移完成")
}

func copyTable(src, dst *sql.DB, table string) (int, error) {
	rows, err := src.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}

	quoted := make([]string, len(cols))
	ph := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = `"` + c + `"`
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	// audit 的自增主键由 PG 生成，跳过 id 列
	skipID := table == "audit"
	useQuoted := quoted
	usePh := ph
	if skipID {
		useQuoted = quoted[1:]
		usePh = ph[:len(ph)-1]
	}

	insertSQL := fmt.Sprintf(
		"INSERT INTO %s (%s) VALUES (%s) ON CONFLICT DO NOTHING",
		`"`+table+`"`,
		strings.Join(useQuoted, ","),
		strings.Join(usePh, ","),
	)

	n := 0
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return n, err
		}
		argVals := vals
		if skipID {
			argVals = vals[1:]
		}
		if _, err := dst.Exec(insertSQL, argVals...); err != nil {
			return n, fmt.Errorf("第 %d 行: %w", n+1, err)
		}
		n++
	}
	return n, rows.Err()
}
