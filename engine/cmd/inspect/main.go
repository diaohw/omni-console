// Command inspect 打印元数据库中的连接/分组/审计/DDL 历史，便于排查。
package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	dsn := os.Getenv("OMNI_DSN")
	if dsn == "" {
		dsn = "host=127.0.0.1 port=5432 user=postgres password=postgres dbname=omni_console sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	fmt.Println("=== ddl_history 表结构 ===")
	printTable(db, "ddl_history")

	fmt.Println("\n=== ddl_history 最近 5 条 ===")
	rows, err := db.Query(`SELECT id, ts, "user", conn_id, database_name, schema_name, table_name,
       action, length(before_ddl), length(statements), result, duration_ms
FROM ddl_history ORDER BY id DESC LIMIT 5`)
	if err != nil {
		fmt.Println("  err:", err)
	} else {
		defer rows.Close()
		for rows.Next() {
			var id, ts, beforeLen, sqlLen, dur int64
			var user, connID, database, schema, table, action, result string
			if err := rows.Scan(&id, &ts, &user, &connID, &database, &schema, &table,
				&action, &beforeLen, &sqlLen, &result, &dur); err != nil {
				fmt.Println("  scan err:", err)
				continue
			}
			if len(result) > 60 {
				result = result[:60] + "…"
			}
			fmt.Printf("  #%d %s db=%s %s.%s action=%s before=%dB sql=%dB %dms result=%q\n",
				id, time.Unix(ts, 0).Format("01-02 15:04:05"), database, schema, table,
				action, beforeLen, sqlLen, dur, result)
		}
	}

	fmt.Println("\n=== ddl_history 索引 ===")
	irows, err := db.Query(`SELECT indexname, indexdef FROM pg_indexes WHERE tablename = 'ddl_history'`)
	if err == nil {
		defer irows.Close()
		for irows.Next() {
			var n, d string
			_ = irows.Scan(&n, &d)
			fmt.Printf("  %s\n    %s\n", n, d)
		}
	}

	_ = filepath.Join
}

// printTable 从 information_schema 拼出建表语句。
func printTable(db *sql.DB, table string) {
	rows, err := db.Query(`
SELECT column_name, data_type, character_maximum_length,
       is_nullable, COALESCE(column_default, '')
FROM information_schema.columns
WHERE table_name = $1 AND table_schema = 'public'
ORDER BY ordinal_position`, table)
	if err != nil {
		fmt.Println("  err:", err)
		return
	}
	defer rows.Close()

	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s (\n", table)
	first := true
	for rows.Next() {
		var name, typ, nullable, def string
		var maxLen sql.NullInt64
		if err := rows.Scan(&name, &typ, &maxLen, &nullable, &def); err != nil {
			continue
		}
		if maxLen.Valid {
			typ = fmt.Sprintf("%s(%d)", typ, maxLen.Int64)
		}
		if !first {
			b.WriteString(",\n")
		}
		first = false
		fmt.Fprintf(&b, "    %-14s %-18s", name, typ)
		if nullable == "NO" {
			b.WriteString(" NOT NULL")
		}
		if def != "" {
			b.WriteString(" DEFAULT " + def)
		}
	}
	b.WriteString("\n);")
	fmt.Println(b.String())
}
