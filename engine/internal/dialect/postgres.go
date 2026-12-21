package dialect

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"omni-console/engine/internal/conn"
)

// PostgresDialect PostgreSQL 协议族方言，兼容 openGauss / GaussDB / KingbaseES / PolarDB(PG) / 瀚高 / 优炫 / GBase 8s。
type PostgresDialect struct{}

// defaultConnectTimeout 默认连接超时。
// 目标库不讲 PG 协议（例如拿 PG 协议去接达梦）时，握手会一直等回包，
// 实测能挂 20s 以上，前端 30s 就超时了；给个默认上限让失败早点暴露。
const defaultConnectTimeout = 10 * time.Second

func (PostgresDialect) ID() conn.ConnType { return conn.TypePostgres }

func (PostgresDialect) Open(cfg *conn.ConnConfig) (*sql.DB, error) {
	// sslmode：未启用 SSL → disable；启用 → 按模式映射
	sslmode := "disable"
	if cfg.SSL != nil && cfg.SSL.Enabled {
		switch cfg.SSL.Mode {
		case "verify-full":
			sslmode = "verify-full"
		case "verify-ca":
			sslmode = "verify-ca"
		case "required", "require":
			sslmode = "require"
		default:
			sslmode = "prefer"
		}
	}

	connStr := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.Database, sslmode,
	)
	pgCfg, err := pgx.ParseConfig(connStr)
	if err != nil {
		return nil, err
	}

	// 高级参数：连接超时 / 自定义运行时参数
	if adv := cfg.Advanced; adv != nil {
		if adv.ConnectTimeout > 0 {
			pgCfg.ConnectTimeout = time.Duration(adv.ConnectTimeout) * time.Second
		}
	}
	if pgCfg.ConnectTimeout <= 0 {
		pgCfg.ConnectTimeout = defaultConnectTimeout
	}

	// 自定义证书：覆盖 pgx 的 TLS 配置
	if cfg.SSL != nil && cfg.SSL.Enabled && (cfg.SSL.CA != "" || cfg.SSL.Cert != "") {
		tlsCfg := &tls.Config{ServerName: cfg.Host}
		if cfg.SSL.Mode != "verify-full" {
			tlsCfg.InsecureSkipVerify = true
		}
		if cfg.SSL.CA != "" {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM([]byte(cfg.SSL.CA)) {
				return nil, errors.New("CA 证书格式无效")
			}
			tlsCfg.RootCAs = pool
		}
		if cfg.SSL.Cert != "" && cfg.SSL.Key != "" {
			cert, err := tls.X509KeyPair([]byte(cfg.SSL.Cert), []byte(cfg.SSL.Key))
			if err != nil {
				return nil, fmt.Errorf("客户端证书/私钥无效: %w", err)
			}
			tlsCfg.Certificates = []tls.Certificate{cert}
		}
		pgCfg.TLSConfig = tlsCfg
	}

	return stdlib.OpenDB(*pgCfg), nil
}

func (PostgresDialect) Databases(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT datname FROM pg_database WHERE datistemplate = false ORDER BY datname")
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

func (PostgresDialect) Schemas(ctx context.Context, db *sql.DB) ([]string, error) {
	// 过滤所有系统 schema：pg_catalog / information_schema / pg_temp_* / pg_toast*
	rows, err := db.QueryContext(ctx, `SELECT schema_name FROM information_schema.schemata
WHERE schema_name NOT IN ('pg_catalog', 'information_schema')
  AND schema_name NOT LIKE 'pg\_%'
ORDER BY schema_name`)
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

// Tables 列出表（含注释与估算行数）。
// 行数取 pg_class.reltuples：ANALYZE 过的表是估算值，从未分析的表为 -1。
// 这里把负数原样映射成 -1（「未知」），前端原样展示；
// 若直接留 0，界面会把它当成「真的 0 行」。
func (PostgresDialect) Tables(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	query := `SELECT t.table_schema, t.table_name, t.table_type,
       COALESCE(obj_description(c.oid, 'pg_class'), ''),
       CASE WHEN c.reltuples < 0 THEN -1 ELSE c.reltuples::bigint END
FROM information_schema.tables t
JOIN pg_class c ON c.relname = t.table_name
JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = t.table_schema
WHERE t.table_schema NOT IN ('pg_catalog','information_schema')`
	if schema != "" {
		query += " AND t.table_schema = '" + schema + "'"
	}
	query += " ORDER BY t.table_name"
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TableMeta
	for rows.Next() {
		var sch, name, typ, comment string
		var estRows int64
		if err := rows.Scan(&sch, &name, &typ, &comment, &estRows); err != nil {
			return nil, err
		}
		kind := "table"
		if typ == "VIEW" {
			kind = "view"
		}
		out = append(out, TableMeta{Schema: sch, Name: name, Type: kind, Comment: comment, Rows: estRows})
	}
	return out, rows.Err()
}

func (PostgresDialect) Columns(ctx context.Context, db *sql.DB, schema, table string) ([]ColumnMeta, error) {
	if schema == "" {
		schema = "public"
	}
	// 长度/小数位在 information_schema；主键与注释需从 pg_constraint / pg_description 关联取
	const query = `
SELECT c.column_name,
       c.data_type,
       c.is_nullable,
       COALESCE(c.column_default, ''),
       -- 只有「支持长度」的类型才取长度：
       -- 字符用 character_maximum_length；decimal/numeric 用 precision；
       -- 时间用 datetime_precision（timestamp(6) 合法）。
       -- 整数的 numeric_precision 是位宽（smallint=16），不能当长度用。
       CASE
           WHEN c.character_maximum_length IS NOT NULL THEN c.character_maximum_length
           WHEN c.data_type IN ('numeric', 'decimal') THEN COALESCE(c.numeric_precision, 0)
           WHEN c.data_type LIKE 'time%' OR c.data_type LIKE 'timestamp%'
                THEN COALESCE(c.datetime_precision, 0)
           ELSE 0
       END,
       CASE
           WHEN c.data_type IN ('numeric', 'decimal') THEN COALESCE(c.numeric_scale, 0)
           ELSE 0
       END,
       (c.is_identity = 'YES' OR COALESCE(c.column_default, '') LIKE 'nextval%'),
       COALESCE(c.generation_expression, ''),
       COALESCE(c.collation_name, ''),
       COALESCE(pk.is_pk, false),
       COALESCE(col_description(att.attrelid, att.attnum), '')
FROM information_schema.columns c
LEFT JOIN pg_class rel
       ON rel.relname = c.table_name
LEFT JOIN pg_namespace nsp
       ON nsp.oid = rel.relnamespace AND nsp.nspname = c.table_schema
LEFT JOIN pg_attribute att
       ON att.attrelid = rel.oid AND att.attname = c.column_name
LEFT JOIN (
    SELECT con.conrelid, a.attname, true AS is_pk
    FROM pg_constraint con
    JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = ANY(con.conkey)
    WHERE con.contype = 'p'
) pk ON pk.conrelid = rel.oid AND pk.attname = c.column_name
WHERE c.table_name = $1 AND c.table_schema = $2
ORDER BY c.ordinal_position`
	rows, err := db.QueryContext(ctx, query, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ColumnMeta
	for rows.Next() {
		var name, typ, nullable, def, comment, generated, collation sql.NullString
		var length, scale int
		var isPK, autoInc bool
		// 顺序必须与 SQL 一致：..., length, scale, autoInc, generated, isPK, comment
		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale,
			&autoInc, &generated, &collation, &isPK, &comment); err != nil {
			return nil, err
		}
		out = append(out, ColumnMeta{
			Name:       name.String,
			DataType:   typ.String,
			Nullable:   nullable.String == "YES",
			PrimaryKey: isPK,
			Default:    def.String,
			Comment:       comment.String,
			Length:        length,
			Scale:         scale,
			AutoIncrement: autoInc,
			Generated:     generated.String,
			Collation:     collation.String,
		})
	}
	return out, rows.Err()
}

func (PostgresDialect) TableDDL(ctx context.Context, db *sql.DB, schema, table string) (string, error) {
	cols, err := PostgresDialect{}.Columns(ctx, db, schema, table)
	if err != nil {
		return "", err
	}
	qualified := table
	if schema != "" {
		qualified = schema + "." + table
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s (\n", qualified)
	for i, c := range cols {
		comma := ","
		if i == len(cols)-1 {
			comma = ""
		}
		null := ""
		if !c.Nullable {
			null = " NOT NULL"
		}
		fmt.Fprintf(&b, "  %s %s%s%s\n", c.Name, c.DataType, null, comma)
	}
	b.WriteString(");")
	return b.String(), nil
}

func (PostgresDialect) Views(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	query := "SELECT table_schema, table_name FROM information_schema.views WHERE table_schema NOT IN ('pg_catalog','information_schema')"
	if schema != "" {
		query += " AND table_schema = '" + schema + "'"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TableMeta
	for rows.Next() {
		var sch, name string
		if err := rows.Scan(&sch, &name); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{Schema: sch, Name: name, Type: "view"})
	}
	return out, rows.Err()
}

func (PostgresDialect) Indexes(ctx context.Context, db *sql.DB, schema, table string) ([]IndexMeta, error) {
	if schema == "" {
		schema = "public"
	}
	// 走 pg_index：indisprimary 能准确识别主键自动创建的索引（xxx_pkey）
	const query = `
SELECT c.relname,
       pg_get_indexdef(ix.indexrelid),
       ix.indisprimary,
       COALESCE(am.amname, ''),
       COALESCE(pg_get_expr(ix.indpred, ix.indrelid), '')
FROM pg_index ix
JOIN pg_class c ON c.oid = ix.indexrelid
JOIN pg_class t ON t.oid = ix.indrelid
JOIN pg_namespace n ON n.oid = t.relnamespace
LEFT JOIN pg_am am ON am.oid = c.relam
WHERE t.relname = $1 AND n.nspname = $2
ORDER BY ix.indisprimary DESC, c.relname`
	rows, err := db.QueryContext(ctx, query, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IndexMeta
	for rows.Next() {
		var name, def, method, where string
		var primary bool
		if err := rows.Scan(&name, &def, &primary, &method, &where); err != nil {
			return nil, err
		}
		out = append(out, IndexMeta{
			Name:    name,
			Columns: extractIndexCols(def),
			Unique:  primary || strings.Contains(def, "UNIQUE"),
			Primary: primary,
			Method:  method,
			Where:   where,
			RawDef:  def,
		})
	}
	return out, rows.Err()
}

func (PostgresDialect) Procedures(ctx context.Context, db *sql.DB, schema string) ([]ProcedureMeta, error) {
	query := "SELECT routine_name, routine_type FROM information_schema.routines WHERE routine_schema NOT IN ('pg_catalog','information_schema')"
	if schema != "" {
		query += " AND routine_schema = '" + schema + "'"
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

func (PostgresDialect) ForeignKeys(ctx context.Context, db *sql.DB, schema, table string) ([]ForeignKeyMeta, error) {
	if schema == "" {
		schema = "public"
	}
	// PostgreSQL 的 information_schema.key_column_usage 不含 referenced_* 列，
	// 必须走 pg_constraint + pg_attribute 展开复合外键。
	const query = `
SELECT con.conname,
       att.attname,
       ref.relname,
       refatt.attname,
       con.confdeltype::text,
       con.confupdtype::text
FROM pg_constraint con
JOIN pg_class rel ON rel.oid = con.conrelid
JOIN pg_namespace nsp ON nsp.oid = rel.relnamespace
JOIN pg_class ref ON ref.oid = con.confrelid
JOIN LATERAL unnest(con.conkey, con.confkey) AS k(attnum, refattnum) ON true
JOIN pg_attribute att ON att.attrelid = rel.oid AND att.attnum = k.attnum
JOIN pg_attribute refatt ON refatt.attrelid = ref.oid AND refatt.attnum = k.refattnum
WHERE con.contype = 'f' AND nsp.nspname = $1 AND rel.relname = $2
ORDER BY con.conname, att.attnum`
	rows, err := db.QueryContext(ctx, query, schema, table)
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
			OnDelete: FKActionPG(delRule), OnUpdate: FKActionPG(updRule),
		})
	}
	return out, rows.Err()
}

func (PostgresDialect) Checks(ctx context.Context, db *sql.DB, schema, table string) ([]CheckMeta, error) {
	if schema == "" {
		schema = "public"
	}
	const query = `
SELECT con.conname, pg_get_constraintdef(con.oid), NOT con.convalidated
FROM pg_constraint con
JOIN pg_class rel ON rel.oid = con.conrelid
JOIN pg_namespace nsp ON nsp.oid = rel.relnamespace
WHERE nsp.nspname = $1 AND rel.relname = $2 AND con.contype = 'c'`
	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CheckMeta
	for rows.Next() {
		var c CheckMeta
		if err := rows.Scan(&c.Name, &c.Expression, &c.NotValid); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (p PostgresDialect) Stats(ctx context.Context, db *sql.DB, cfg *conn.ConnConfig) (*ServerInfo, error) {
	out := &ServerInfo{Databases: []DatabaseStat{}}
	_ = db.QueryRowContext(ctx, "SHOW server_version").Scan(&out.Version)

	// 实例级：逐项查询，避免单列类型差异导致整行 Scan 失败
	_ = db.QueryRowContext(ctx, "SELECT current_setting('max_connections')::int").
		Scan(&out.MaxConnections)
	_ = db.QueryRowContext(ctx,
		"SELECT EXTRACT(EPOCH FROM (now() - pg_postmaster_start_time()))::bigint").
		Scan(&out.UptimeSeconds)
	_ = db.QueryRowContext(ctx, "SELECT current_setting('server_encoding')").Scan(&out.Charset)
	_ = db.QueryRowContext(ctx,
		"SELECT datcollate FROM pg_database WHERE datname = current_database()").Scan(&out.Collation)
	_ = db.QueryRowContext(ctx,
		"SELECT count(*) FROM pg_stat_activity WHERE datname IS NOT NULL").Scan(&out.ThreadsConnected)

	// 事务量（提交 + 回滚，跨库可查）
	_ = db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(xact_commit + xact_rollback), 0) FROM pg_stat_database").
		Scan(&out.Questions)
	// 慢查询依赖 pg_stat_statements 扩展，未安装时保持 0
	_ = db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(calls), 0) FROM pg_stat_statements").Scan(&out.SlowQueries)

	// 库列表：pg_database_size 可跨库取总大小
	const q = `
SELECT d.datname,
       pg_database_size(d.datname),
       pg_encoding_to_char(d.encoding),
       COALESCE(d.datcollate, '')
FROM pg_database d
WHERE d.datallowconn
ORDER BY d.datname`
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d DatabaseStat
		if err := rows.Scan(&d.Name, &d.TotalSize, &d.Charset, &d.Collation); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out.Databases = append(out.Databases, d)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}

	// 表数 / 数据 / 索引大小：PG 不支持跨库查系统表，逐库建连接统计
	if cfg != nil {
		for i := range out.Databases {
			d := &out.Databases[i]
			cp := *cfg
			cp.Database = d.Name
			sub, err := p.Open(&cp)
			if err != nil {
				continue
			}
			_ = sub.QueryRowContext(ctx, `
SELECT COUNT(*),
       COALESCE(SUM(pg_relation_size(c.oid)), 0),
       COALESCE(SUM(pg_indexes_size(c.oid)), 0)
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r'
  AND n.nspname NOT IN ('pg_catalog', 'information_schema')`).
				Scan(&d.Tables, &d.DataSize, &d.IndexSize)
			_ = sub.Close()
		}
	}
	return out, nil
}

func (PostgresDialect) Triggers(ctx context.Context, db *sql.DB, schema, table string) ([]TriggerMeta, error) {
	if schema == "" {
		schema = "public"
	}
	const query = `
SELECT tg.tgname,
       CASE
         WHEN (tg.tgtype & 2) <> 0 THEN 'BEFORE'
         WHEN (tg.tgtype & 64) <> 0 THEN 'INSTEAD OF'
         ELSE 'AFTER'
       END AS timing,
       CASE
         WHEN (tg.tgtype & 4) <> 0 THEN 'INSERT'
         WHEN (tg.tgtype & 16) <> 0 THEN 'UPDATE'
         WHEN (tg.tgtype & 8) <> 0 THEN 'DELETE'
         ELSE 'OTHER'
       END AS event
FROM pg_trigger tg
JOIN pg_class rel ON rel.oid = tg.tgrelid
JOIN pg_namespace nsp ON nsp.oid = rel.relnamespace
WHERE nsp.nspname = $1 AND rel.relname = $2 AND NOT tg.tgisinternal`
	rows, err := db.QueryContext(ctx, query, schema, table)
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

func extractIndexCols(def string) []string {
	start := strings.Index(def, "(")
	end := strings.LastIndex(def, ")")
	if start < 0 || end <= start {
		return nil
	}
	parts := strings.Split(def[start+1:end], ",")
	cols := make([]string, 0, len(parts))
	for _, p := range parts {
		cols = append(cols, strings.TrimSpace(p))
	}
	return cols
}

func (PostgresDialect) Paginate(query string, offset, limit int) string {
	// 注意顺序：LIMIT <行数> OFFSET <偏移>
	return limitOffset(query, offset, limit)
}

func (PostgresDialect) EscapeIdent(name string) string {
	return quoteIdent(name, `"`)
}

// MaterializedViews 列出物化视图（pg_matviews）。
func (PostgresDialect) MaterializedViews(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	if schema == "" {
		schema = "public"
	}
	const query = `
SELECT m.schemaname, m.matviewname, m.ispopulated,
       pg_relation_size(format('%I.%I', m.schemaname, m.matviewname)) AS bytes
FROM pg_matviews m
WHERE m.schemaname = $1
ORDER BY m.matviewname`
	rows, err := db.QueryContext(ctx, query, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TableMeta
	for rows.Next() {
		var sch, name string
		var populated bool
		var bytes int64
		if err := rows.Scan(&sch, &name, &populated, &bytes); err != nil {
			return nil, err
		}
		comment := "物化视图"
		if !populated {
			comment = "物化视图（未填充）"
		}
		out = append(out, TableMeta{Schema: sch, Name: name, Type: "matview", Comment: comment, Rows: -1})
	}
	return out, rows.Err()
}
