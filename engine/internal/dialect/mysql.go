package dialect

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"strings"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/go-sql-driver/mysql"

	"omni-console/engine/internal/conn"
)

// MySQLDialect MySQL 协议族方言，兼容 TiDB / OceanBase(MySQL 模式) / TDSQL / PolarDB(MySQL) / GBase 8a。
type MySQLDialect struct{}

func (MySQLDialect) ID() conn.ConnType { return conn.TypeMySQL }

func (MySQLDialect) Open(cfg *conn.ConnConfig) (*sql.DB, error) {
	mc := mysql.NewConfig()
	mc.User = cfg.User
	mc.Passwd = cfg.Password
	mc.Net = "tcp"
	mc.Addr = fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	mc.DBName = cfg.Database
	mc.ParseTime = true
	mc.Loc = time.UTC
	mc.Params = map[string]string{"charset": "utf8mb4"}

	// 高级参数：字符集 / 超时 / 自定义
	if adv := cfg.Advanced; adv != nil {
		if adv.Charset != "" {
			mc.Params["charset"] = adv.Charset
		}
		if adv.ConnectTimeout > 0 {
			mc.Timeout = time.Duration(adv.ConnectTimeout) * time.Second
		}
		if adv.ReadTimeout > 0 {
			mc.ReadTimeout = time.Duration(adv.ReadTimeout) * time.Second
		}
		if adv.WriteTimeout > 0 {
			mc.WriteTimeout = time.Duration(adv.WriteTimeout) * time.Second
		}
	}

	// SSL：启用时注册自定义 TLS 配置
	if cfg.SSL != nil && cfg.SSL.Enabled {
		name, err := registerMySQLTLS(cfg)
		if err != nil {
			return nil, err
		}
		mc.TLSConfig = name
	} else if cfg.SSL != nil && cfg.SSL.Mode == "disabled" {
		mc.TLSConfig = "false"
	}

	return sql.Open("mysql", mc.FormatDSN())
}

// registerMySQLTLS 根据 SSL 配置构建并注册 TLS，返回注册名。
func registerMySQLTLS(cfg *conn.ConnConfig) (string, error) {
	ssl := cfg.SSL
	tlsCfg := &tls.Config{ServerName: cfg.Host}
	if ssl.Mode != "verify-full" {
		// require / verify-ca / preferred / disabled 不校验主机名
		tlsCfg.InsecureSkipVerify = true
	}
	if ssl.CA != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ssl.CA)) {
			return "", errors.New("CA 证书格式无效")
		}
		tlsCfg.RootCAs = pool
	}
	if ssl.Cert != "" && ssl.Key != "" {
		cert, err := tls.X509KeyPair([]byte(ssl.Cert), []byte(ssl.Key))
		if err != nil {
			return "", fmt.Errorf("客户端证书/私钥无效: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	name := "omni-" + cfg.ID
	if err := mysql.RegisterTLSConfig(name, tlsCfg); err != nil {
		return "", err
	}
	return name, nil
}

func (MySQLDialect) Databases(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SHOW DATABASES")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (MySQLDialect) Schemas(_ context.Context, _ *sql.DB) ([]string, error) {
	return nil, nil
}

func (MySQLDialect) Tables(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	query := `SELECT table_name, table_rows, table_comment,
       COALESCE(engine, ''), COALESCE(table_collation, ''),
       COALESCE(SUBSTRING_INDEX(table_collation, '_', 1), ''),
       COALESCE(row_format, ''), COALESCE(auto_increment, 0)
FROM information_schema.tables WHERE table_type = 'BASE TABLE'`
	if schema != "" {
		query += " AND table_schema = '" + schema + "'"
	} else {
		query += " AND table_schema = DATABASE()"
	}
	query += " ORDER BY table_name"
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TableMeta
	for rows.Next() {
		var name, comment, engine, collation, charset, rowFormat string
		// table_rows 是 InnoDB 的估算值，某些引擎/表（如回收站、统计信息缺失）会给 NULL；
		// 扫描进 sql.NullInt64，NULL 归一成 -1（「未知」），前端原样展示。
		var tableRows, autoInc sql.NullInt64
		if err := rows.Scan(&name, &tableRows, &comment, &engine, &collation, &charset,
			&rowFormat, &autoInc); err != nil {
			return nil, err
		}
		estRows := int64(-1)
		if tableRows.Valid {
			estRows = tableRows.Int64
		}
		out = append(out, TableMeta{
			Schema: schema, Name: name, Type: "table", Comment: comment, Rows: estRows,
			Engine: engine, Charset: charset, Collation: collation,
			RowFormat: rowFormat, AutoIncrement: autoInc.Int64,
		})
	}
	return out, rows.Err()
}

func (MySQLDialect) Columns(ctx context.Context, db *sql.DB, schema, table string) ([]ColumnMeta, error) {
	// 用 information_schema 而不是 SHOW COLUMNS：需要单独拿到长度与小数位
	query := `SELECT column_name, data_type, is_nullable, column_key, column_default, column_comment,
       CASE
           WHEN character_maximum_length IS NOT NULL THEN character_maximum_length
           WHEN data_type IN ('decimal', 'numeric') THEN COALESCE(numeric_precision, 0)
           WHEN data_type IN ('time', 'datetime', 'timestamp') THEN COALESCE(datetime_precision, 0)
           ELSE 0
       END,
       CASE
           WHEN data_type IN ('decimal', 'numeric') THEN COALESCE(numeric_scale, 0)
           ELSE 0
       END,
       (COALESCE(extra, '') LIKE '%auto_increment%'),
       COALESCE(generation_expression, ''),
       COALESCE(column_type, ''),
       COALESCE(collation_name, ''),
       COALESCE(character_set_name, ''),
       COALESCE(extra, ''),
       EXISTS (
           SELECT 1 FROM information_schema.statistics s
           WHERE s.table_schema = c.table_schema
             AND s.table_name = c.table_name
             AND s.index_name = 'PRIMARY'
             AND s.column_name = c.column_name
       ),
       COALESCE((
           SELECT s.collation FROM information_schema.statistics s
           WHERE s.table_schema = c.table_schema
             AND s.table_name = c.table_name
             AND s.index_name = 'PRIMARY'
             AND s.column_name = c.column_name
       ), 'A')
FROM information_schema.columns c WHERE c.table_name = ?`
	args := []any{table}
	if schema != "" {
		query += " AND c.table_schema = ?"
		args = append(args, schema)
	} else {
		query += " AND c.table_schema = DATABASE()"
	}
	query += " ORDER BY c.ordinal_position"

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ColumnMeta
	for rows.Next() {
		var name, typ, nullable, key, def, comment, generated sql.NullString
		var rawType, collation, charset, extra sql.NullString
		var length, scale int
		var autoInc, isPK bool
		var pkOrder string
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &charset, &extra,
			&isPK, &pkOrder); err != nil {
			return nil, err
		}
		out = append(out, ColumnMeta{
			Name:       name.String,
			DataType:   typ.String,
			Nullable:   nullable.String == "YES",
			PrimaryKey: isPK,
			PKDesc:     pkOrder == "D",
			Default:    def.String,
			Comment:       comment.String,
			Length:        length,
			Scale:         scale,
			AutoIncrement: autoInc,
			Generated:     generated.String,
			RawType:       rawType.String,
			Collation:     collation.String,
			Charset:       charset.String,
			OnUpdate:      extractOnUpdate(extra.String),
		})
	}
	return out, rows.Err()
}

func (MySQLDialect) TableDDL(ctx context.Context, db *sql.DB, schema, table string) (string, error) {
	qualified := MySQLDialect{}.EscapeIdent(table)
	if schema != "" {
		qualified = MySQLDialect{}.EscapeIdent(schema) + "." + qualified
	}
	var name, ddl string
	err := db.QueryRowContext(ctx, "SHOW CREATE TABLE "+qualified).Scan(&name, &ddl)
	return ddl, err
}

func (MySQLDialect) Views(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	query := "SELECT table_name FROM information_schema.views WHERE table_schema = DATABASE()"
	if schema != "" {
		query = "SELECT table_name FROM information_schema.views WHERE table_schema = '" + schema + "'"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TableMeta
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{Schema: schema, Name: name, Type: "view"})
	}
	return out, rows.Err()
}

func (MySQLDialect) Indexes(ctx context.Context, db *sql.DB, schema, table string) ([]IndexMeta, error) {
	build := func(withExpr bool) string {
		exprCol := "''"
		if withExpr {
			exprCol = "COALESCE(expression, '')"
		}
		q := "SELECT index_name, column_name, non_unique, index_type, COALESCE(sub_part, 0), " +
			exprCol + ", COALESCE(index_comment, '')" +
			" FROM information_schema.statistics WHERE table_name = '" + table + "'"
		if schema != "" {
			q += " AND table_schema = '" + schema + "'"
		} else {
			q += " AND table_schema = DATABASE()"
		}
		return q + " ORDER BY index_name, seq_in_index"
	}
	rows, err := db.QueryContext(ctx, build(true))
	if err != nil {
		// MySQL 8.0.13 以下没有 expression 列，回退
		rows, err = db.QueryContext(ctx, build(false))
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()

	order := []string{}
	byName := map[string]*IndexMeta{}
	for rows.Next() {
		var name, method, expr, comment string
		var column sql.NullString
		var nonUnique, subPart int
		if err := rows.Scan(&name, &column, &nonUnique, &method, &subPart, &expr, &comment); err != nil {
			return nil, err
		}
		idx, ok := byName[name]
		if !ok {
			idx = &IndexMeta{
				Name:    name,
				Unique:  nonUnique == 0,
				Primary: name == "PRIMARY",
				Method:  method,
			}
			byName[name] = idx
			order = append(order, name)
		}
		if column.String != "" {
			idx.Columns = append(idx.Columns, column.String)
			idx.SubParts = append(idx.SubParts, subPart)
		}
		if expr != "" {
			idx.Expressions = append(idx.Expressions, expr)
		}
		if comment != "" {
			idx.Comment = comment
		}
	}
	out := make([]IndexMeta, 0, len(order))
	for _, k := range order {
		out = append(out, *byName[k])
	}
	return out, rows.Err()
}

func (MySQLDialect) Procedures(ctx context.Context, db *sql.DB, schema string) ([]ProcedureMeta, error) {
	query := "SELECT routine_name, routine_type FROM information_schema.routines WHERE routine_schema = DATABASE()"
	if schema != "" {
		query = "SELECT routine_name, routine_type FROM information_schema.routines WHERE routine_schema = '" + schema + "'"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProcedureMeta
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			return nil, err
		}
		out = append(out, ProcedureMeta{Name: name, Type: typ})
	}
	return out, rows.Err()
}

func (MySQLDialect) ForeignKeys(ctx context.Context, db *sql.DB, schema, table string) ([]ForeignKeyMeta, error) {
	query := `SELECT k.constraint_name, k.column_name, k.referenced_table_name, k.referenced_column_name,
       COALESCE(r.delete_rule, ''), COALESCE(r.update_rule, '')
FROM information_schema.key_column_usage k
LEFT JOIN information_schema.referential_constraints r
       ON r.constraint_name = k.constraint_name AND r.constraint_schema = k.table_schema
WHERE k.table_name = '` + table + `' AND k.referenced_table_name IS NOT NULL`
	if schema != "" {
		query += " AND table_schema = '" + schema + "'"
	} else {
		query += " AND table_schema = DATABASE()"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ForeignKeyMeta
	for rows.Next() {
		var name, col, refTable, refCol, delRule, updRule string
		if err := rows.Scan(&name, &col, &refTable, &refCol, &delRule, &updRule); err != nil {
			return nil, err
		}
		out = append(out, ForeignKeyMeta{
			Name: name, Column: col, RefTable: refTable, RefColumn: refCol,
			OnDelete: normFK(delRule), OnUpdate: normFK(updRule),
		})
	}
	return out, rows.Err()
}

func (MySQLDialect) Checks(ctx context.Context, db *sql.DB, schema, table string) ([]CheckMeta, error) {
	query := `
SELECT tc.constraint_name, cc.check_clause
FROM information_schema.table_constraints tc
JOIN information_schema.check_constraints cc
  ON tc.constraint_schema = cc.constraint_schema
 AND tc.constraint_name = cc.constraint_name
WHERE tc.table_name = ? AND tc.constraint_type = 'CHECK'`
	args := []any{table}
	if schema != "" {
		query += " AND tc.table_schema = ?"
		args = append(args, schema)
	} else {
		query += " AND tc.table_schema = DATABASE()"
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CheckMeta
	for rows.Next() {
		var c CheckMeta
		if err := rows.Scan(&c.Name, &c.Expression); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (MySQLDialect) Stats(ctx context.Context, db *sql.DB, _ *conn.ConnConfig) (*ServerInfo, error) {
	out := &ServerInfo{Databases: []DatabaseStat{}}

	// 实例级：版本 / 主机 / 端口 / 字符集 / 缓冲池 / 最大连接数
	var port int64
	var pool int64
	var maxConn int64
	_ = db.QueryRowContext(ctx, `
SELECT VERSION(), @@version_comment, @@hostname, @@port, @@socket,
       @@character_set_server, @@collation_server,
       @@innodb_buffer_pool_size, @@max_connections`).Scan(
		&out.Version, &out.VersionComment, &out.Hostname, &port, &out.Socket,
		&out.Charset, &out.Collation, &pool, &maxConn,
	)
	out.Port = strconv.FormatInt(port, 10)
	out.BufferPoolSize = int64Ptr(pool)
	out.MaxConnections = int64Ptr(maxConn)

	// 运行态：Uptime / 连接数 / 查询量 / 慢查询
	rows, err := db.QueryContext(ctx, `
SHOW GLOBAL STATUS WHERE Variable_name IN ('Uptime','Threads_connected','Questions','Slow_queries')`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var name, val string
			if rows.Scan(&name, &val) != nil {
				continue
			}
			n, _ := strconv.ParseInt(val, 10, 64)
			switch name {
			case "Uptime":
				out.UptimeSeconds = int64Ptr(n)
			case "Threads_connected":
				out.ThreadsConnected = int64Ptr(n)
			case "Questions":
				out.Questions = int64Ptr(n)
			case "Slow_queries":
				out.SlowQueries = int64Ptr(n)
			}
		}
	}

	const q = `
SELECT t.TABLE_SCHEMA,
       COUNT(*),
       COALESCE(SUM(t.DATA_LENGTH), 0),
       COALESCE(SUM(t.INDEX_LENGTH), 0),
       COALESCE(s.DEFAULT_CHARACTER_SET_NAME, ''),
       COALESCE(s.DEFAULT_COLLATION_NAME, '')
FROM information_schema.TABLES t
LEFT JOIN information_schema.SCHEMATA s ON s.SCHEMA_NAME = t.TABLE_SCHEMA
GROUP BY t.TABLE_SCHEMA, s.DEFAULT_CHARACTER_SET_NAME, s.DEFAULT_COLLATION_NAME
ORDER BY t.TABLE_SCHEMA`
	dbRows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer dbRows.Close()

	for dbRows.Next() {
		var d DatabaseStat
		if err := dbRows.Scan(&d.Name, &d.Tables, &d.DataSize, &d.IndexSize, &d.Charset, &d.Collation); err != nil {
			return nil, err
		}
		d.TotalSize = d.DataSize + d.IndexSize
		out.Databases = append(out.Databases, d)
	}
	return out, dbRows.Err()
}

func (MySQLDialect) Triggers(ctx context.Context, db *sql.DB, schema, table string) ([]TriggerMeta, error) {
	query := `
SELECT trigger_name, action_timing, event_manipulation
FROM information_schema.triggers
WHERE event_object_table = ?`
	args := []any{table}
	if schema != "" {
		query += " AND event_object_schema = ?"
		args = append(args, schema)
	} else {
		query += " AND event_object_schema = DATABASE()"
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TriggerMeta
	for rows.Next() {
		var t TriggerMeta
		if err := rows.Scan(&t.Name, &t.Timing, &t.Event); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (MySQLDialect) Paginate(query string, offset, limit int) string {
	return commaLimit(query, offset, limit)
}

func (MySQLDialect) EscapeIdent(name string) string {
	return quoteIdent(name, "`")
}

// normFK 归一化外键动作（MySQL 原样是 "NO ACTION" / "CASCADE" / "SET NULL"）。
func normFK(v string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "CASCADE", "RESTRICT", "SET NULL", "SET DEFAULT":
		return strings.ToUpper(strings.TrimSpace(v))
	default:
		return ""
	}
}

// extractOnUpdate 从 EXTRA 里取出 "on update CURRENT_TIMESTAMP" 的表达式部分。
func extractOnUpdate(extra string) string {
	low := strings.ToLower(extra)
	const marker = "on update "
	i := strings.Index(low, marker)
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(extra[i+len(marker):])
}

// MaterializedViews MySQL 不支持物化视图。
func (MySQLDialect) MaterializedViews(_ context.Context, _ *sql.DB, _ string) ([]TableMeta, error) {
	return nil, nil
}
