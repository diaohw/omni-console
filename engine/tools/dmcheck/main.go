// Command dmcheck 是达梦（DM8）接入的能力探针。
//
// 用途：在真实达梦环境上逐项验证 Omni Console 引擎对达梦的假设是否成立，
// 而不是等用户点了「测试连接」才发现某条元数据 SQL 在达梦上跑不通。
//
// 它复用产品同一套代码路径（dialect.DMDialect + sqlexec.Executor），
// 因此通过即代表引擎侧功能可用，失败也能定位到具体能力项。
//
// 用法：
//
//	go run ./tools/dmcheck -host 127.0.0.1 -port 5236 -user SYSDBA -pass SYSDBA
//	go run ./tools/dmcheck -host 127.0.0.1 -schema SYSDBA -table T_USER -verbose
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
	"omni-console/engine/internal/sqlexec"
)

type checker struct {
	db      *sql.DB
	exec    *sqlexec.Executor
	cfg     *conn.ConnConfig
	schema  string
	table   string
	verbose bool

	passed int
	failed int
}

func main() {
	host := flag.String("host", "127.0.0.1", "达梦实例地址")
	port := flag.Int("port", 5236, "达梦实例端口")
	user := flag.String("user", "SYSDBA", "用户名")
	pass := flag.String("pass", "SYSDBA", "密码")
	database := flag.String("database", "", "默认库（可空，达梦一般用模式代替）")
	schema := flag.String("schema", "SYSDBA", "用于元数据探测的模式名")
	table := flag.String("table", "", "可选的表名，用于 DDL 采集回环探测")
	timeout := flag.Duration("timeout", 15*time.Second, "单次探测超时")
	verbose := flag.Bool("verbose", false, "打印每条探测 SQL")
	flag.Parse()

	cfg := &conn.ConnConfig{
		Name:     "dmcheck",
		Category: conn.CategoryDatabase,
		Type:     conn.TypeDM,
		Host:     *host,
		Port:     *port,
		User:     *user,
		Password: *pass,
		Database: *database,
		Schema:   *schema,
		Advanced: &conn.AdvancedConfig{ConnectTimeout: int(timeout.Seconds())},
	}

	fmt.Printf("达梦能力探针  目标=%s:%d 用户=%s 模式=%s\n", *host, *port, *user, *schema)
	fmt.Println(strings.Repeat("-", 64))

	d, err := dialect.MustGet(conn.TypeDM)
	if err != nil {
		fail("加载达梦方言", err)
		os.Exit(1)
	}
	db, err := d.Open(cfg)
	if err != nil {
		fail("构造连接（达梦 DM 协议驱动）", err)
		summarize(0, 1)
		os.Exit(1)
	}
	defer db.Close()

	c := &checker{
		db:      db,
		exec:    sqlexec.NewExecutor(nil),
		cfg:     cfg,
		schema:  *schema,
		table:   *table,
		verbose: *verbose,
	}
	defer c.exec.Close()

	// 1. 握手：这一步失败说明协议层假设不成立，后续都没有意义
	var handshakeErr error
	if !c.check("协议握手 / Ping", func(ctx context.Context) (string, error) {
		handshakeErr = db.PingContext(ctx)
		if handshakeErr != nil {
			return "", handshakeErr
		}
		return "TCP + 认证通过", nil
	}) {
		fmt.Println(strings.Repeat("-", 64))
		summarize(c.passed, c.failed)
		if isNetworkError(handshakeErr) {
			fmt.Println("\n结论：连不上目标端口，属于网络/实例问题，尚未触及协议层。")
			fmt.Println("请先确认实例已启动、端口（默认 5236）与防火墙策略，再重跑本探针。")
		} else {
			fmt.Println("\n结论：达梦拒绝了 DM 协议握手，请检查账号密码、实例状态与驱动版本。")
		}
		os.Exit(1)
	}

	// 2. 最基础的 SELECT
	c.check("SELECT 1", func(ctx context.Context) (string, error) {
		var n int
		err := db.QueryRowContext(ctx, "SELECT 1").Scan(&n)
		return fmt.Sprintf("返回值=%d", n), err
	})

	// 3. 版本信息（达梦沿用 Oracle 风格 v$ 视图）
	c.check("版本视图 v$version", func(ctx context.Context) (string, error) {
		var banner string
		err := db.QueryRowContext(ctx, "SELECT banner FROM v$version").Scan(&banner)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(firstLine(banner)), nil
	})

	// 4. 分页语法：方言层 Paginate 生成的是 LIMIT n OFFSET m
	c.check("分页语法 LIMIT/OFFSET", func(ctx context.Context) (string, error) {
		var n int
		q := "SELECT 1 AS a FROM DUAL UNION ALL SELECT 2 FROM DUAL LIMIT 1 OFFSET 1"
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			return "", err
		}
		if n != 2 {
			return "", fmt.Errorf("分页结果不符：期望 2，实际 %d", n)
		}
		return "LIMIT 1 OFFSET 1 → 2", nil
	})

	// 5. 双引号标识符：方言层按 PostgreSQL 规则引用标识符
	c.check("标识符双引号", func(ctx context.Context) (string, error) {
		rows, err := db.QueryContext(ctx, `SELECT 1 AS "MixedCase"`)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return "", err
		}
		if len(cols) == 0 || cols[0] != "MixedCase" {
			return "", fmt.Errorf("列名大小写未保留：%v", cols)
		}
		return "列名按原样返回", nil
	})

	// 6. 参数占位符：database/sql 传参依赖驱动支持 ? 或 $n
	c.check("参数占位符 ?", func(ctx context.Context) (string, error) {
		var v int
		if err := db.QueryRowContext(ctx, "SELECT ? FROM DUAL", 7).Scan(&v); err != nil {
			return "", err
		}
		if v != 7 {
			return "", fmt.Errorf("参数未生效：期望 7，实际 %d", v)
		}
		return "绑定参数往返正常", nil
	})

	// 7. 元数据视图：方言层元数据查询的基础（达梦走 Oracle 风格 DBA_*）
	c.check("DBA_TABLES 元数据视图", func(ctx context.Context) (string, error) {
		var n int
		err := db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM DBA_TABLES").Scan(&n)
		return fmt.Sprintf("可见表数=%d", n), err
	})

	// 8. 方言元数据接口：产品结构树直接依赖
	c.check("方言层 Tables()", func(ctx context.Context) (string, error) {
		list, err := d.Tables(ctx, db, c.schema)
		if err != nil {
			return "", err
		}
		names := make([]string, 0, 3)
		for i, t := range list {
			if i >= 3 {
				break
			}
			names = append(names, t.Name)
		}
		return fmt.Sprintf("%d 张表，例如 %s", len(list), strings.Join(names, ", ")), nil
	})

	// 8.1 模式列表：达梦的 schema 即用户
	c.check("方言层 Schemas()", func(ctx context.Context) (string, error) {
		list, err := d.Schemas(ctx, db)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d 个模式：%s", len(list), strings.Join(head(list, 5), ", ")), nil
	})

	// 8.2 切模式：SQL 里裸表名要靠它命中目标模式
	c.check("SET SCHEMA 切模式", func(ctx context.Context) (string, error) {
		// SET SCHEMA 是非查询语句，只能用 Exec（用 Query 会返回「非查询SQL语句」）
		if _, err := db.ExecContext(ctx, `SET SCHEMA "`+c.schema+`"`); err != nil {
			return "", err
		}
		var now string
		if err := db.QueryRowContext(ctx,
			"SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA')").Scan(&now); err != nil {
			return "", err
		}
		if now != c.schema {
			return "", fmt.Errorf("切模式未生效：期望 %s，实际 %s", c.schema, now)
		}
		if c.cfg.Schema != "" {
			_, _ = db.ExecContext(ctx, `SET SCHEMA "`+c.cfg.Schema+`"`)
		}
		return "当前模式=" + now, nil
	})

	// 8.3 列 / 索引 / 视图 / 过程 / 统计：设计表与结构树都要用
	if c.table != "" {
		c.check("方言层 Columns()", func(ctx context.Context) (string, error) {
			cols, err := d.Columns(ctx, db, c.schema, c.table)
			if err != nil {
				return "", err
			}
			desc := make([]string, 0, 3)
			for i, col := range cols {
				if i >= 3 {
					break
				}
				desc = append(desc, fmt.Sprintf("%s %s", col.Name, col.DataType))
			}
			return fmt.Sprintf("%d 列：%s", len(cols), strings.Join(desc, ", ")), nil
		})
		c.check("方言层 Indexes()", func(ctx context.Context) (string, error) {
			list, err := d.Indexes(ctx, db, c.schema, c.table)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%d 个索引", len(list)), nil
		})
		c.check("方言层 ForeignKeys()", func(ctx context.Context) (string, error) {
			list, err := d.ForeignKeys(ctx, db, c.schema, c.table)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%d 个外键", len(list)), nil
		})
	} else {
		fmt.Println("[SKIP] Columns / Indexes / ForeignKeys（未指定 -table）")
	}
	c.check("方言层 Views()", func(ctx context.Context) (string, error) {
		list, err := d.Views(ctx, db, c.schema)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d 个视图", len(list)), nil
	})
	c.check("方言层 Procedures()", func(ctx context.Context) (string, error) {
		list, err := d.Procedures(ctx, db, c.schema)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d 个过程/函数", len(list)), nil
	})
	c.check("方言层 Stats()", func(ctx context.Context) (string, error) {
		info, err := d.Stats(ctx, db, c.cfg)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("版本=%s，%d 个模式有容量数据", info.Version, len(info.Databases)), nil
	})

	// 9. 流式游标：分块拉取在达梦上必须同样成立
	c.check("流式游标分块", func(ctx context.Context) (string, error) {
		sqlText := strings.Join([]string{
			"SELECT 1 AS a FROM DUAL", "SELECT 2 FROM DUAL", "SELECT 3 FROM DUAL",
			"SELECT 4 FROM DUAL", "SELECT 5 FROM DUAL",
		}, " UNION ALL ")
		first, err := c.exec.StreamStart(ctx, c.cfg, "dmcheck", sqlText, 0, 2)
		if err != nil {
			return "", err
		}
		if len(first.Rows) != 2 || first.Done {
			return "", fmt.Errorf("首块应 2 行且未结束，实际 %d 行 done=%v", len(first.Rows), first.Done)
		}
		last, err := c.exec.StreamFetch("dmcheck", first.QueryID, 10)
		if err != nil {
			return "", err
		}
		if !last.Done || last.Fetched != 5 {
			return "", fmt.Errorf("收尾块应为 3 行且 done=true，实际累计 %d done=%v", last.Fetched, last.Done)
		}
		return "首块 2 行 + 次块 3 行，游标正常关闭", nil
	})

	// 10. DDL 采集（可选）：结构树「设计表」依赖
	if c.table != "" {
		c.check("DDL 采集回环", func(ctx context.Context) (string, error) {
			def, err := c.exec.SnapshotTable(ctx, c.cfg, c.schema, c.table)
			if err != nil {
				return "", err
			}
			ddl, err := sqlexec.DefinitionToDDL(conn.TypeDM, def)
			if err != nil {
				return "", err
			}
			if c.verbose {
				fmt.Println("\n--- 重建出的 DDL（可人工核对）---")
				fmt.Println(ddl)
				fmt.Println("--- DDL 结束 ---")
				fmt.Println()
			}
			return fmt.Sprintf("采集到 %d 个字段，重建 DDL %d 字符", len(def.Columns), len(ddl)), nil
		})
	} else {
		fmt.Println("[SKIP] DDL 采集回环（未指定 -table）")
	}

	fmt.Println(strings.Repeat("-", 64))
	summarize(c.passed, c.failed)
	if c.failed > 0 {
		fmt.Println("\n结论：达梦接入存在阻塞项，按上面 [FAIL] 的条目逐个修方言实现。")
		os.Exit(1)
	}
	fmt.Println("\n结论：全部通过，达梦方言实现可用。")
}

func (c *checker) check(name string, fn func(context.Context) (string, error)) bool {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	detail, err := fn(ctx)
	cost := time.Since(start).Milliseconds()
	if err != nil {
		c.failed++
		fmt.Printf("[FAIL] %-22s %4dms  %v\n", name, cost, err)
		return false
	}
	c.passed++
	if c.verbose {
		fmt.Printf("[ OK ] %-22s %4dms  %s\n", name, cost, detail)
	} else {
		fmt.Printf("[ OK ] %-22s %4dms  %s\n", name, cost, truncate(detail, 48))
	}
	return true
}

func fail(step string, err error) {
	fmt.Printf("[FAIL] %s: %v\n", step, err)
}

// isNetworkError 区分「连不上」与「协议不兼容」：前者不该得出达梦不可用的结论。
func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{
		"dial tcp", "connectex", "connection refused", "i/o timeout",
		"no such host", "network is unreachable", "connection timed out",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func summarize(passed, failed int) {
	fmt.Printf("结果：%d 项通过，%d 项失败\n", passed, failed)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// head 截取切片前 n 个元素。
func head[T any](in []T, n int) []T {
	if len(in) <= n {
		return in
	}
	return in[:n]
}
