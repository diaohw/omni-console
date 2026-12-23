package dialect

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	clickhouse "github.com/ClickHouse/clickhouse-go/v2"

	"omni-console/engine/internal/conn"
)

// ClickHouseDialect ClickHouse 方言：走 clickhouse-go/v2 原生协议（HTTP 端口自动切换 HTTP 协议），
// 元数据基于 system.* 表。模型上「库」即数据库（一个连接默认绑定一个 database），没有独立模式层。
type ClickHouseDialect struct{}

func (ClickHouseDialect) ID() conn.ConnType { return conn.TypeClickHouse }

// Open 建立 ClickHouse 连接池。
//
// 协议选择：Extra["protocol"] 显式指定 native / http 时优先；否则端口为 8123 / 8443
// （ClickHouse 默认 HTTP(S) 端口）时用 HTTP，其余用原生 TCP 协议（默认 9000）。
// 由 clickhouse.OpenDB 惰性建连：sql.Open 阶段不发起网络 IO，与其它方言保持一致。
func (ClickHouseDialect) Open(cfg *conn.ConnConfig) (*sql.DB, error) {
	if cfg == nil {
		return nil, errors.New("clickhouse: 缺少连接配置")
	}
	proto := clickhouse.Native
	switch strings.ToLower(strings.TrimSpace(cfg.Extra["protocol"])) {
	case "http", "https":
		proto = clickhouse.HTTP
	case "native", "tcp":
		proto = clickhouse.Native
	default:
		if cfg.Port == 8123 || cfg.Port == 8443 {
			proto = clickhouse.HTTP
		}
	}

	port := cfg.Port
	if port == 0 {
		if proto == clickhouse.HTTP {
			port = 8123
		} else {
			port = 9000
		}
	}

	opts := &clickhouse.Options{
		Protocol: proto,
		Addr:     []string{net.JoinHostPort(cfg.Host, strconv.Itoa(port))},
		Auth: clickhouse.Auth{
			Database: cfg.Database,
			Username: cfg.User,
			Password: cfg.Password,
		},
	}

	if adv := cfg.Advanced; adv != nil {
		if adv.ConnectTimeout > 0 {
			opts.DialTimeout = time.Duration(adv.ConnectTimeout) * time.Second
		}
		if adv.ReadTimeout > 0 {
			opts.ReadTimeout = time.Duration(adv.ReadTimeout) * time.Second
		}
	}

	if cfg.SSL != nil && cfg.SSL.Enabled {
		tlsCfg, err := clickhouseTLSConfig(cfg)
		if err != nil {
			return nil, err
		}
		opts.TLS = tlsCfg
	}

	return clickhouse.OpenDB(opts), nil
}

// clickhouseTLSConfig 按 SSL 配置构建 *tls.Config（与 MySQL 方言同语义）。
func clickhouseTLSConfig(cfg *conn.ConnConfig) (*tls.Config, error) {
	ssl := cfg.SSL
	tlsCfg := &tls.Config{ServerName: cfg.Host}
	if ssl.Mode != "verify-full" {
		// require / verify-ca 不校验主机名
		tlsCfg.InsecureSkipVerify = true
	}
	if ssl.CA != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ssl.CA)) {
			return nil, errors.New("CA 证书格式无效")
		}
		tlsCfg.RootCAs = pool
	}
	if ssl.Cert != "" && ssl.Key != "" {
		cert, err := tls.X509KeyPair([]byte(ssl.Cert), []byte(ssl.Key))
		if err != nil {
			return nil, fmt.Errorf("客户端证书/私钥无效: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	return tlsCfg, nil
}

// chQuote 用反引号引用标识符（内嵌反引号双写）。
func chQuote(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// chIdentOk 判断索引表达式是否只是单个列名（用于区分列索引与表达式索引）。
func chIdentOk(expr string) bool {
	if expr == "" {
		return false
	}
	for i, r := range expr {
		ok := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9' && i > 0)
		if !ok {
			return false
		}
	}
	return true
}

// chEsc 转义单引号字符串字面量。
func chEsc(s string) string { return strings.ReplaceAll(s, "'", "''") }

func (ClickHouseDialect) Databases(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM system.databases ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := scanStrings(rows)
	if out == nil {
		out = []string{}
	}
	return out, err
}

func (ClickHouseDialect) Schemas(_ context.Context, _ *sql.DB) ([]string, error) {
	return nil, nil
}

// Tables 列出表（排除视图 / 物化视图 / 字典）。
func (ClickHouseDialect) Tables(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	where := "database = ?"
	args := []any{schema}
	if schema == "" {
		where = "database = currentDatabase()"
		args = nil
	}
	// total_rows 在 ClickHouse 里是 Nullable(UInt64)：不能直接与 -1 做 ifNull（无公共超类型），
	// 先用 isNull 区分未知行数，再统一转 Int64。
	base := "SELECT name, engine, if(isNull(total_rows), -1, toInt64(ifNull(total_rows, 0))), toInt64(ifNull(total_bytes, 0)), ifNull(comment, '')" +
		" FROM system.tables WHERE " + where +
		" AND engine NOT IN ('View', 'MaterializedView', 'Dictionary')" +
		// 物化视图在 Atomic 库下会生成 .inner_id.<uuid> / .inner.<name> 内部表，不是用户表
		" AND name NOT LIKE '.inner%' ORDER BY name"

	rows, err := db.QueryContext(ctx, base, args...)
	if err != nil {
		// 旧版 ClickHouse（< 21.6）system.tables 没有 comment 列，回退到不含注释的查询
		fallback := "SELECT name, engine, if(isNull(total_rows), -1, toInt64(ifNull(total_rows, 0))), toInt64(ifNull(total_bytes, 0))" +
			" FROM system.tables WHERE " + where +
			" AND engine NOT IN ('View', 'MaterializedView', 'Dictionary')" +
			" AND name NOT LIKE '.inner%' ORDER BY name"
		fbRows, fbErr := db.QueryContext(ctx, fallback, args...)
		if fbErr != nil {
			return nil, err
		}
		defer fbRows.Close()
		out := []TableMeta{}
		for fbRows.Next() {
			var name, engine string
			var rowsEst, bytes int64
			if serr := fbRows.Scan(&name, &engine, &rowsEst, &bytes); serr != nil {
				return nil, serr
			}
			out = append(out, TableMeta{Schema: schema, Name: name, Type: "table", Rows: rowsEst, Engine: engine})
		}
		return out, fbRows.Err()
	}
	defer rows.Close()

	out := []TableMeta{}
	for rows.Next() {
		var name, engine, comment string
		var rowsEst, bytes int64
		if err := rows.Scan(&name, &engine, &rowsEst, &bytes, &comment); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{
			Schema: schema, Name: name, Type: "table", Comment: comment,
			Rows: rowsEst, Engine: engine,
		})
	}
	return out, rows.Err()
}

// Columns 从 system.columns 读取列元数据。
// DataType 取去掉 Nullable(...) 包装后的基础类型；RawType 保留原始完整类型（含 Nullable / LowCardinality 等）。
func (ClickHouseDialect) Columns(ctx context.Context, db *sql.DB, schema, table string) ([]ColumnMeta, error) {
	where := "database = ? AND table = ?"
	args := []any{schema, table}
	if schema == "" {
		where = "database = currentDatabase() AND table = ?"
		args = []any{table}
	}

	rows, err := db.QueryContext(ctx,
		"SELECT name, type, ifNull(default_kind, ''), ifNull(default_expression, ''), ifNull(comment, ''), toInt64(is_in_primary_key)"+
			" FROM system.columns WHERE "+where+" ORDER BY position", args...)
	if err != nil {
		// 旧版本没有 comment 列，回退
		fbRows, fbErr := db.QueryContext(ctx,
			"SELECT name, type, ifNull(default_kind, ''), ifNull(default_expression, ''), toInt64(is_in_primary_key)"+
				" FROM system.columns WHERE "+where+" ORDER BY position", args...)
		if fbErr != nil {
			return nil, err
		}
		defer fbRows.Close()
		out := []ColumnMeta{}
		for fbRows.Next() {
			var name, typ, kind, expr string
			var pk int64
			if serr := fbRows.Scan(&name, &typ, &kind, &expr, &pk); serr != nil {
				return nil, serr
			}
			out = append(out, chColumnMeta(name, typ, kind, expr, "", pk))
		}
		return out, fbRows.Err()
	}
	defer rows.Close()

	out := []ColumnMeta{}
	for rows.Next() {
		var name, typ, kind, expr, comment string
		var pk int64
		if err := rows.Scan(&name, &typ, &kind, &expr, &comment, &pk); err != nil {
			return nil, err
		}
		out = append(out, chColumnMeta(name, typ, kind, expr, comment, pk))
	}
	return out, rows.Err()
}

// chNullableOuter 判断类型的最外层是否可空：Nullable(T) 或 LowCardinality(Nullable(T))。
// 只有这两种才是「列可空」；Array(Nullable(String)) 这类嵌套内部的可空不代表列可空。
func chNullableOuter(typ string) bool {
	low := strings.ToLower(strings.TrimSpace(typ))
	if strings.HasPrefix(low, "nullable(") && strings.HasSuffix(low, ")") {
		return true
	}
	if strings.HasPrefix(low, "lowcardinality(") && strings.HasSuffix(low, ")") {
		inner := strings.TrimSpace(low[len("lowcardinality(") : len(low)-1])
		return strings.HasPrefix(inner, "nullable(") && strings.HasSuffix(inner, ")")
	}
	return false
}

// chBaseType 逐层剥掉最外层的 Nullable(...) / LowCardinality(...) 包装，得到基础类型名。
func chBaseType(typ string) string {
	t := strings.TrimSpace(typ)
	for {
		low := strings.ToLower(t)
		switch {
		case strings.HasPrefix(low, "nullable(") && strings.HasSuffix(t, ")"):
			t = strings.TrimSpace(t[len("nullable(") : len(t)-1])
		case strings.HasPrefix(low, "lowcardinality(") && strings.HasSuffix(t, ")"):
			t = strings.TrimSpace(t[len("lowcardinality(") : len(t)-1])
		default:
			return t
		}
	}
}

func chColumnMeta(name, typ, kind, expr, comment string, pk int64) ColumnMeta {
	nullable := chNullableOuter(typ)
	base := typ
	if nullable {
		base = chBaseType(typ)
	}
	cm := ColumnMeta{
		Name:       name,
		DataType:   base,
		Nullable:   nullable,
		PrimaryKey: pk != 0,
		Comment:    comment,
		RawType:    typ,
	}
	// default_expression 在 ClickHouse 里已经是可直接内联的 SQL 表达式（字符串带引号、函数带括号）。
	// MATERIALIZED / ALIAS / EPHEMERAL 列也保留其表达式（重建时作为 DEFAULT 保存计算逻辑近似语义）。
	if strings.TrimSpace(expr) != "" {
		cm.Default = expr
	}
	return cm
}

// TableDDL 用原生 SHOW CREATE TABLE 获取完整建表语句（保真）。
func (ClickHouseDialect) TableDDL(ctx context.Context, db *sql.DB, schema, table string) (string, error) {
	target := chQuote(table)
	if schema != "" {
		target = chQuote(schema) + "." + target
	}
	var ddl string
	if err := db.QueryRowContext(ctx, "SHOW CREATE TABLE "+target).Scan(&ddl); err != nil {
		return "", err
	}
	return ddl, nil
}

func (ClickHouseDialect) Views(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	return chTablesByEngine(ctx, db, schema, "View", "view")
}

func (ClickHouseDialect) MaterializedViews(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	return chTablesByEngine(ctx, db, schema, "MaterializedView", "matview")
}

func chTablesByEngine(ctx context.Context, db *sql.DB, schema, engine, typ string) ([]TableMeta, error) {
	where := "database = ?"
	args := []any{schema, engine}
	if schema == "" {
		where = "database = currentDatabase()"
		args = []any{engine}
	}
	rows, err := db.QueryContext(ctx,
		"SELECT name FROM system.tables WHERE "+where+" AND engine = ? ORDER BY name", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TableMeta{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{Schema: schema, Name: name, Type: typ, Rows: -1, Engine: engine})
	}
	return out, rows.Err()
}

// Indexes 列出数据跳过索引（data skipping indices）。ClickHouse 没有传统 B-Tree 索引，
// 主键由 ORDER BY / PRIMARY KEY 表达，不在此列。
func (ClickHouseDialect) Indexes(ctx context.Context, db *sql.DB, schema, table string) ([]IndexMeta, error) {
	where := "database = ? AND table = ?"
	args := []any{schema, table}
	if schema == "" {
		where = "database = currentDatabase() AND table = ?"
		args = []any{table}
	}
	rows, err := db.QueryContext(ctx,
		"SELECT name, ifNull(expr, ''), ifNull(type, ''), toInt64(ifNull(granularity, 1))"+
			" FROM system.data_skipping_indices WHERE "+where+" ORDER BY name", args...)
	if err != nil {
		// 旧版本 system.data_skipping_indices 不存在或结构不同：视为没有二级索引
		return []IndexMeta{}, nil
	}
	defer rows.Close()
	out := []IndexMeta{}
	for rows.Next() {
		var name, expr, typ string
		var granularity int64
		if err := rows.Scan(&name, &expr, &typ, &granularity); err != nil {
			return nil, err
		}
		ix := IndexMeta{Name: name, Method: typ}
		if chIdentOk(expr) {
			ix.Columns = []string{expr}
		} else if expr != "" {
			ix.Expressions = []string{expr}
		}
		out = append(out, ix)
	}
	return out, rows.Err()
}

// Procedures 列出用户自定义函数（ClickHouse 没有存储过程，UDF 以 FUNCTION 表示）。
func (ClickHouseDialect) Procedures(ctx context.Context, db *sql.DB, _ string) ([]ProcedureMeta, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT name FROM system.functions WHERE origin = 'SQLUserDefined' ORDER BY name")
	if err != nil {
		// 旧版本 system.functions 没有 origin 列：无法区分内置/用户函数，返回空
		return []ProcedureMeta{}, nil
	}
	defer rows.Close()
	out := []ProcedureMeta{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, ProcedureMeta{Name: name, Type: "FUNCTION"})
	}
	return out, rows.Err()
}

// ForeignKeys ClickHouse 不支持外键约束。
func (ClickHouseDialect) ForeignKeys(context.Context, *sql.DB, string, string) ([]ForeignKeyMeta, error) {
	return []ForeignKeyMeta{}, nil
}

// Checks ClickHouse 没有独立的 CHECK 约束对象（列定义里可有约束表达式，但不是可查询元数据）。
func (ClickHouseDialect) Checks(context.Context, *sql.DB, string, string) ([]CheckMeta, error) {
	return []CheckMeta{}, nil
}

// Triggers ClickHouse 不支持触发器。
func (ClickHouseDialect) Triggers(context.Context, *sql.DB, string, string) ([]TriggerMeta, error) {
	return []TriggerMeta{}, nil
}

// Stats 采集实例信息与各库容量估算（system.tables / system.parts / system.metrics）。
func (ClickHouseDialect) Stats(ctx context.Context, db *sql.DB, cfg *conn.ConnConfig) (*ServerInfo, error) {
	out := &ServerInfo{Databases: []DatabaseStat{}}

	var version string
	if err := db.QueryRowContext(ctx, "SELECT version()").Scan(&version); err != nil {
		return nil, err
	}
	out.Version = version

	if cfg != nil {
		out.Hostname = cfg.Host
		if cfg.Port > 0 {
			out.Port = strconv.Itoa(cfg.Port)
		}
	} else if h, err := chScalarString(ctx, db, "SELECT hostName()"); err == nil {
		out.Hostname = h
	}

	if n, err := chScalarInt(ctx, db, "SELECT toInt64(uptime())"); err == nil {
		out.UptimeSeconds = int64Ptr(n)
	}
	// max_connections 是服务端配置项：新版本在 system.server_settings；旧版本退回到 system.settings。
	if n, err := chScalarInt(ctx, db, "SELECT toInt64OrZero(value) FROM system.server_settings WHERE name = 'max_connections'"); err == nil && n > 0 {
		out.MaxConnections = int64Ptr(n)
	} else if n, err := chScalarInt(ctx, db, "SELECT toInt64OrZero(value) FROM system.settings WHERE name = 'max_connections'"); err == nil && n > 0 {
		out.MaxConnections = int64Ptr(n)
	}
	if n, err := chScalarInt(ctx, db, "SELECT toInt64(sum(value)) FROM system.metrics WHERE metric IN ('TCPConnection', 'HTTPConnection', 'MySQLConnection')"); err == nil {
		out.ThreadsConnected = int64Ptr(n)
	}

	// 表数量（含所有引擎，按库聚合）
	tablesByDB := map[string]int64{}
	if rows, err := db.QueryContext(ctx, "SELECT database, toInt64(count()) FROM system.tables WHERE name NOT LIKE '.inner%' GROUP BY database"); err == nil {
		for rows.Next() {
			var name string
			var cnt int64
			if rows.Scan(&name, &cnt) == nil {
				tablesByDB[name] = cnt
			}
		}
		_ = rows.Err()
		rows.Close()
	}

	// 数据容量（system.parts：仅 MergeTree 家族有 part；其它引擎计 0）
	type sizePair struct{ data, idx int64 }
	sizes := map[string]sizePair{}
	if rows, err := db.QueryContext(ctx,
		"SELECT database, toInt64(sum(bytes_on_disk)), toInt64(sum(primary_key_bytes_in_memory))"+
			" FROM system.parts WHERE active GROUP BY database"); err == nil {
		for rows.Next() {
			var name string
			var data, idx int64
			if rows.Scan(&name, &data, &idx) == nil {
				sizes[name] = sizePair{data: data, idx: idx}
			}
		}
		_ = rows.Err()
		rows.Close()
	}

	if names, err := (ClickHouseDialect{}).Databases(ctx, db); err == nil {
		seen := map[string]bool{}
		for _, name := range names {
			seen[name] = true
			sp := sizes[name]
			out.Databases = append(out.Databases, DatabaseStat{
				Name: name, Tables: tablesByDB[name],
				DataSize: sp.data, IndexSize: sp.idx, TotalSize: sp.data + sp.idx,
			})
		}
		for name, sp := range sizes {
			if seen[name] {
				continue
			}
			out.Databases = append(out.Databases, DatabaseStat{
				Name: name, Tables: tablesByDB[name],
				DataSize: sp.data, IndexSize: sp.idx, TotalSize: sp.data + sp.idx,
			})
		}
	}
	return out, nil
}

// chScalarString 执行返回单个字符串的查询。
func chScalarString(ctx context.Context, db *sql.DB, query string) (string, error) {
	var s string
	err := db.QueryRowContext(ctx, query).Scan(&s)
	return s, err
}

// chScalarInt 执行返回单个整数的查询。
func chScalarInt(ctx context.Context, db *sql.DB, query string) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, query).Scan(&n)
	return n, err
}

// Paginate ClickHouse 支持 LIMIT n OFFSET m。
func (ClickHouseDialect) Paginate(query string, offset, limit int) string {
	return limitOffset(query, offset, limit)
}

// EscapeIdent 用反引号引用标识符（ClickHouse 同时接受反引号与双引号，与 MySQL 一致用反引号）。
func (ClickHouseDialect) EscapeIdent(name string) string {
	return chQuote(name)
}
