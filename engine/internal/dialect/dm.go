package dialect

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "gitee.com/chunanyong/dm" // 达梦 DM8 纯 Go 驱动（database/sql，注册名 "dm"）

	"omni-console/engine/internal/conn"
)

// DMDialect 达梦数据库（DM8）方言。
//
// 达梦既不是 PostgreSQL 线协议，也不兼容 MySQL：它走自己的 DM 协议（默认 5236），
// 因此驱动是独立的一套（gitee.com/chunanyong/dm），元数据也不是 information_schema，
// 而是 Oracle 风格的 DBA_* / V$* 视图。本文件按 Oracle 语义逐项实现，
// 与 pg/mysql 两个方言保持同样的能力面。
type DMDialect struct{}

// dmDefaultConnectTimeout 连接超时：目标端口不通时达梦驱动会一直重试，
// 需要显式设上限，否则前端 30s 先超时、后端还挂着。
const dmDefaultConnectTimeout = 10 * time.Second

// dmSystemSchemas 达梦内置账号，结构树里不展示。
var dmSystemSchemas = []string{"SYS", "SYSAUDITOR", "SYSSSO", "SYSDBO", "CTISYS", "SYSJOB"}

// ID 返回达梦的方言标识。
func (DMDialect) ID() conn.ConnType { return conn.TypeDM }

// Open 建立达梦连接池。
//
// DSN 形如 dm://USER:PASSWORD@host:5236?schema=SYSDBA&connectTimeout=10000。
// 注意驱动不做 URL 解码，账号密码按原样拼入（只影响含 ? 的密码，属已知边界）；
// schema 用参数而非路径段，避免密码里的 '/' 被当成库名分隔符。
func (DMDialect) Open(cfg *conn.ConnConfig) (*sql.DB, error) {
	var b strings.Builder
	b.WriteString("dm://")
	b.WriteString(cfg.User)
	b.WriteByte(':')
	b.WriteString(cfg.Password)
	b.WriteByte('@')
	b.WriteString(cfg.Host)
	b.WriteByte(':')
	b.WriteString(strconv.Itoa(cfg.Port))

	q := url.Values{}
	// 只用 Schema（会话默认模式），不要把 Database 当模式：
	// 达梦的 Database 是实例里的库名（如 DAMENG），拿它当模式会直接报「无效的模式名」
	if cfg.Schema != "" {
		q.Set("schema", cfg.Schema)
	}
	// 与 Oracle 兼容模式最接近；不设则用服务端默认（实例初始化时决定）
	q.Set("compatibleMode", "oracle")
	timeout := dmDefaultConnectTimeout
	if adv := cfg.Advanced; adv != nil && adv.ConnectTimeout > 0 {
		timeout = time.Duration(adv.ConnectTimeout) * time.Second
	}
	q.Set("connectTimeout", strconv.FormatInt(timeout.Milliseconds(), 10))
	b.WriteString("?")
	b.WriteString(q.Encode())

	db, err := sql.Open("dm", b.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db, nil
}

// Databases 达梦是「单实例单库 + 多模式」模型，返回当前库名以支撑「库 → 模式」两级树。
func (DMDialect) Databases(ctx context.Context, db *sql.DB) ([]string, error) {
	var name string
	if err := db.QueryRowContext(ctx, "SELECT NAME FROM V$DATABASE").Scan(&name); err != nil {
		// 低权限账号读不到 V$DATABASE 时，用当前模式名兜底，保证树不为空
		var cur string
		if e2 := db.QueryRowContext(ctx,
			"SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA')").Scan(&cur); e2 != nil {
			return nil, err
		}
		return []string{cur}, nil
	}
	return []string{name}, nil
}

// Schemas 列出模式。
//
// 达梦里「模式」和「用户」不是一回事：建库账号在 DBA_USERS 里，而
// CREATE SCHEMA 建出来的模式只出现在 SYSOBJECTS（TYPE$='SCH'）里，
// 两边取并集才不会漏掉业务模式。
func (DMDialect) Schemas(ctx context.Context, db *sql.DB) ([]string, error) {
	excl := quoteList(dmSystemSchemas)
	rows, err := db.QueryContext(ctx, `SELECT NAME FROM (
    SELECT USERNAME AS NAME FROM DBA_USERS
    UNION
    SELECT NAME FROM SYSOBJECTS WHERE TYPE$ = 'SCH'
) WHERE NAME NOT IN (`+excl+`) ORDER BY NAME`)
	if err != nil {
		// DBA_USERS 不可见（低权限账号）时退到系统对象表
		rows, err = db.QueryContext(ctx,
			"SELECT NAME FROM SYSOBJECTS WHERE TYPE$ = 'SCH' AND NAME NOT IN ("+excl+") ORDER BY NAME")
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	return scanStrings(rows)
}

// Tables 列出表（含注释与估算行数）。
// 行数取 DBA_TABLES.NUM_ROWS：只有跑过 DBMS_STATS / STAT 收集统计信息才有值，
// 否则为 NULL，这里 COALESCE 成 -1（「未知」）。
func (DMDialect) Tables(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	schema = dmSchemaFilter(ctx, db, schema)
	query := `SELECT T.OWNER, T.TABLE_NAME, COALESCE(C.COMMENTS, ''), COALESCE(T.NUM_ROWS, -1)
FROM DBA_TABLES T
LEFT JOIN DBA_TAB_COMMENTS C
       ON C.OWNER = T.OWNER AND C.TABLE_NAME = T.TABLE_NAME
WHERE 1 = 1`
	args := []any{}
	if schema != "" {
		query += " AND T.OWNER = ?"
		args = append(args, schema)
	} else {
		query += " AND T.OWNER NOT IN (" + quoteList(dmSystemSchemas) + ")"
	}
	query += " ORDER BY T.OWNER, T.TABLE_NAME"

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TableMeta{}
	for rows.Next() {
		var owner, name, comment string
		var numRows sql.NullInt64
		if err := rows.Scan(&owner, &name, &comment, &numRows); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{
			Schema: owner, Name: name, Type: "table",
			Comment: comment, Rows: numRows.Int64,
		})
	}
	return out, rows.Err()
}

// Columns 列出列信息：类型/长度/小数位/是否可空/默认值/注释/主键。
func (DMDialect) Columns(ctx context.Context, db *sql.DB, schema, table string) ([]ColumnMeta, error) {
	if schema == "" {
		if err := db.QueryRowContext(ctx,
			"SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA')").Scan(&schema); err != nil {
			return nil, err
		}
	}
	const query = `SELECT C.COLUMN_NAME,
       C.DATA_TYPE,
       CASE WHEN C.NULLABLE = 'Y' THEN 1 ELSE 0 END,
       COALESCE(C.DATA_DEFAULT, ''),
       CASE WHEN C.DATA_TYPE IN ('CHAR','VARCHAR','VARCHAR2','NCHAR','NVARCHAR2',
                                 'BINARY','VARBINARY','CLOB','TEXT')
            THEN COALESCE(C.DATA_LENGTH, 0) ELSE COALESCE(C.DATA_PRECISION, 0) END,
       COALESCE(C.DATA_SCALE, 0),
       COALESCE(CC.COMMENTS, ''),
       CASE WHEN PK.COLUMN_NAME IS NULL THEN 0 ELSE 1 END,
       CASE WHEN BITAND(COALESCE(IDN.INFO2, 0), 1) = 1 THEN 1 ELSE 0 END
FROM DBA_TAB_COLUMNS C
LEFT JOIN DBA_COL_COMMENTS CC
       ON CC.OWNER = C.OWNER AND CC.TABLE_NAME = C.TABLE_NAME AND CC.COLUMN_NAME = C.COLUMN_NAME
LEFT JOIN (
    SELECT K.OWNER, P.TABLE_NAME, P.COLUMN_NAME
    FROM DBA_CONSTRAINTS K
    JOIN DBA_CONS_COLUMNS P
      ON P.OWNER = K.OWNER AND P.CONSTRAINT_NAME = K.CONSTRAINT_NAME
    WHERE K.CONSTRAINT_TYPE = 'P'
) PK ON PK.OWNER = C.OWNER AND PK.TABLE_NAME = C.TABLE_NAME AND PK.COLUMN_NAME = C.COLUMN_NAME
LEFT JOIN (
    -- 达梦自增列没有独立字段，靠 SYSCOLUMNS.INFO2 的最低位标识。
    -- 必须带上模式名：同名表（如 SYS_USER）在多个模式下都存在，只按表名+列名
    -- 关联会让每个列匹配到多行，列元数据成倍膨胀（曾表现为 19 列变 38 列，
    -- 前端拿 38 个结果列去 Scan 19 个目标，整张表报「加载数据失败」）。
    SELECT O.NAME AS TBL_NAME, SC.NAME AS COL_NAME, SCH.NAME AS SCH_NAME, SC.INFO2
    FROM SYSCOLUMNS SC
    JOIN SYSOBJECTS O ON O.ID = SC.ID
    JOIN SYSOBJECTS SCH ON SCH.ID = O.SCHID AND SCH.TYPE$ = 'SCH'
    WHERE O.SUBTYPE$ = 'UTAB'
) IDN ON IDN.SCH_NAME = C.OWNER AND IDN.TBL_NAME = C.TABLE_NAME AND IDN.COL_NAME = C.COLUMN_NAME
WHERE C.OWNER = ? AND C.TABLE_NAME = ?
ORDER BY C.COLUMN_ID`

	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ColumnMeta{}
	for rows.Next() {
		var name, typ, def, comment string
		var nullable, isPK, isIdentity int
		var length, scale int64
		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale, &comment, &isPK, &isIdentity); err != nil {
			return nil, err
		}
		out = append(out, ColumnMeta{
			Name:          name,
			DataType:      typ,
			Nullable:      nullable == 1,
			PrimaryKey:    isPK == 1,
			Default:       def,
			Comment:       comment,
			Length:        int(length),
			Scale:         int(scale),
			AutoIncrement: isIdentity == 1,
		})
	}
	return out, rows.Err()
}

// TableDDL 返回建表语句：达梦没有 SHOW CREATE TABLE，
// 由 Executor.SnapshotTable + DefinitionToDDL 结构化重建（与 PostgreSQL 同一路径）。
func (DMDialect) TableDDL(ctx context.Context, db *sql.DB, schema, table string) (string, error) {
	cols, err := DMDialect{}.Columns(ctx, db, schema, table)
	if err != nil {
		return "", err
	}
	qualified := quoteIdent(table, `"`)
	if schema != "" {
		qualified = quoteIdent(schema, `"`) + "." + qualified
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s (\n", qualified)
	for i, c := range cols {
		comma := ","
		if i == len(cols)-1 {
			comma = ""
		}
		null := " NOT NULL"
		if c.Nullable {
			null = ""
		}
		ident := ""
		if c.AutoIncrement {
			ident = " IDENTITY(1, 1)"
		}
		fmt.Fprintf(&b, "  %s %s%s%s%s\n", quoteIdent(c.Name, `"`), dmTypeExpr(c), ident, null, comma)
	}
	b.WriteString(");")
	if comment := dmTableComment(ctx, db, schema, table); comment != "" {
		fmt.Fprintf(&b, "\nCOMMENT ON TABLE %s IS '%s';",
			qualified, strings.ReplaceAll(comment, "'", "''"))
	}
	return b.String(), nil
}

// Views 列出视图。
func (DMDialect) Views(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error) {
	schema = dmSchemaFilter(ctx, db, schema)
	query := "SELECT OWNER, VIEW_NAME FROM DBA_VIEWS WHERE 1 = 1"
	args := []any{}
	if schema != "" {
		query += " AND OWNER = ?"
		args = append(args, schema)
	} else {
		query += " AND OWNER NOT IN (" + quoteList(dmSystemSchemas) + ")"
	}
	query += " ORDER BY OWNER, VIEW_NAME"
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TableMeta{}
	for rows.Next() {
		var owner, name string
		if err := rows.Scan(&owner, &name); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{Schema: owner, Name: name, Type: "view"})
	}
	return out, rows.Err()
}

// MaterializedViews 达梦的物化视图元数据视图（DBA_MVIEWS）并非所有版本可用，
// 统一返回空，能力位在 caps 里关闭。
func (DMDialect) MaterializedViews(context.Context, *sql.DB, string) ([]TableMeta, error) {
	return []TableMeta{}, nil
}

// Indexes 列出索引：唯一性 / 类型 / 组成列 / 是否主键索引。
func (DMDialect) Indexes(ctx context.Context, db *sql.DB, schema, table string) ([]IndexMeta, error) {
	if schema == "" {
		if err := db.QueryRowContext(ctx,
			"SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA')").Scan(&schema); err != nil {
			return nil, err
		}
	}
	const query = `SELECT I.INDEX_NAME, I.UNIQUENESS, COALESCE(I.INDEX_TYPE, ''),
       COALESCE(C.COLUMN_NAME, ''), COALESCE(C.COLUMN_POSITION, 0),
       CASE WHEN K.CONSTRAINT_NAME IS NULL THEN 0 ELSE 1 END
FROM DBA_INDEXES I
LEFT JOIN DBA_IND_COLUMNS C
       ON C.INDEX_OWNER = I.OWNER AND C.INDEX_NAME = I.INDEX_NAME
LEFT JOIN DBA_CONSTRAINTS K
       ON K.OWNER = I.OWNER AND K.CONSTRAINT_TYPE = 'P' AND K.INDEX_NAME = I.INDEX_NAME
WHERE I.TABLE_OWNER = ? AND I.TABLE_NAME = ?
  AND COALESCE(I.INDEX_TYPE, '') NOT IN ('CLUSTER', 'VIRTUAL')
ORDER BY I.INDEX_NAME, C.COLUMN_POSITION`
	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []IndexMeta{}
	pos := map[string]int{}
	for rows.Next() {
		var name, uniqueness, indexType, column string
		var columnPos, isPK int64
		if err := rows.Scan(&name, &uniqueness, &indexType, &column, &columnPos, &isPK); err != nil {
			return nil, err
		}
		idx, seen := pos[name]
		if !seen {
			// 达梦会为外键自动维护 VIRTUAL 索引、为堆表维护 CLUSTER 索引，
			// 这些都在 SQL 里过滤掉了；剩下没有字段的索引说明元数据不可用，也无法还原
			if column == "" {
				continue
			}
			// 只有位图索引要在 DDL 里显式声明，其余都是普通 B 树索引
			method := ""
			if strings.Contains(strings.ToUpper(indexType), "BITMAP") {
				method = "bitmap"
			}
			out = append(out, IndexMeta{
				Name:    name,
				Unique:  strings.EqualFold(uniqueness, "UNIQUE"),
				Primary: isPK == 1,
				Method:  method,
				Columns: []string{},
			})
			idx = len(out) - 1
			pos[name] = idx
		}
		if column != "" {
			out[idx].Columns = append(out[idx].Columns, column)
		}
	}
	return out, rows.Err()
}

// Procedures 列出存储过程与函数。
func (DMDialect) Procedures(ctx context.Context, db *sql.DB, schema string) ([]ProcedureMeta, error) {
	schema = dmSchemaFilter(ctx, db, schema)
	query := `SELECT OWNER, OBJECT_NAME, OBJECT_TYPE FROM DBA_OBJECTS
WHERE OBJECT_TYPE IN ('PROCEDURE', 'FUNCTION')`
	args := []any{}
	if schema != "" {
		query += " AND OWNER = ?"
		args = append(args, schema)
	} else {
		query += " AND OWNER NOT IN (" + quoteList(dmSystemSchemas) + ")"
	}
	query += " ORDER BY OWNER, OBJECT_NAME"
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProcedureMeta{}
	for rows.Next() {
		var owner, name, typ string
		if err := rows.Scan(&owner, &name, &typ); err != nil {
			return nil, err
		}
		out = append(out, ProcedureMeta{Name: name, Type: typ})
	}
	return out, rows.Err()
}

// ForeignKeys 列出外键及其引用列。
func (DMDialect) ForeignKeys(ctx context.Context, db *sql.DB, schema, table string) ([]ForeignKeyMeta, error) {
	if schema == "" {
		if err := db.QueryRowContext(ctx,
			"SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA')").Scan(&schema); err != nil {
			return nil, err
		}
	}
	const query = `SELECT K.CONSTRAINT_NAME, KC.COLUMN_NAME, RC.TABLE_NAME, RKC.COLUMN_NAME,
       COALESCE(K.DELETE_RULE, ''), COALESCE(RC.OWNER, '')
FROM DBA_CONSTRAINTS K
JOIN DBA_CONS_COLUMNS KC
  ON KC.OWNER = K.OWNER AND KC.CONSTRAINT_NAME = K.CONSTRAINT_NAME
JOIN DBA_CONSTRAINTS RC
  ON RC.OWNER = K.R_OWNER AND RC.CONSTRAINT_NAME = K.R_CONSTRAINT_NAME
JOIN DBA_CONS_COLUMNS RKC
  ON RKC.OWNER = RC.OWNER AND RKC.CONSTRAINT_NAME = RC.CONSTRAINT_NAME
     AND RKC.POSITION = KC.POSITION
WHERE K.CONSTRAINT_TYPE = 'R' AND K.OWNER = ? AND K.TABLE_NAME = ?
ORDER BY K.CONSTRAINT_NAME, KC.POSITION`
	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ForeignKeyMeta{}
	for rows.Next() {
		var name, column, refTable, refColumn, deleteRule, refOwner string
		if err := rows.Scan(&name, &column, &refTable, &refColumn, &deleteRule, &refOwner); err != nil {
			return nil, err
		}
		ref := refTable
		if refOwner != "" && refOwner != schema {
			ref = refOwner + "." + refTable
		}
		out = append(out, ForeignKeyMeta{
			Name: name, Column: column, RefTable: ref,
			RefColumn: refColumn, OnDelete: strings.ToUpper(deleteRule),
		})
	}
	return out, rows.Err()
}

// Checks 列出检查约束（过滤达梦为 NOT NULL 自动生成的约束）。
func (DMDialect) Checks(ctx context.Context, db *sql.DB, schema, table string) ([]CheckMeta, error) {
	if schema == "" {
		if err := db.QueryRowContext(ctx,
			"SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA')").Scan(&schema); err != nil {
			return nil, err
		}
	}
	const query = `SELECT CONSTRAINT_NAME, COALESCE(SEARCH_CONDITION, '')
FROM DBA_CONSTRAINTS
WHERE CONSTRAINT_TYPE = 'C' AND OWNER = ? AND TABLE_NAME = ?
ORDER BY CONSTRAINT_NAME`
	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return []CheckMeta{}, nil
	}
	defer rows.Close()
	out := []CheckMeta{}
	for rows.Next() {
		var name, expr string
		if err := rows.Scan(&name, &expr); err != nil {
			return []CheckMeta{}, nil
		}
		if strings.Contains(strings.ToUpper(expr), "IS NOT NULL") {
			continue // NOT NULL 约束不算检查约束
		}
		out = append(out, CheckMeta{Name: name, Expression: expr})
	}
	return out, rows.Err()
}

// Triggers 列出触发器。
func (DMDialect) Triggers(ctx context.Context, db *sql.DB, schema, table string) ([]TriggerMeta, error) {
	query := `SELECT TRIGGER_NAME, COALESCE(TRIGGER_TYPE, ''), COALESCE(TRIGGERING_EVENT, '')
FROM DBA_TRIGGERS WHERE 1 = 1`
	args := []any{}
	if schema != "" {
		query += " AND OWNER = ?"
		args = append(args, schema)
	} else {
		query += " AND OWNER NOT IN (" + quoteList(dmSystemSchemas) + ")"
	}
	if table != "" {
		query += " AND TABLE_NAME = ?"
		args = append(args, table)
	}
	query += " ORDER BY TRIGGER_NAME"
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return []TriggerMeta{}, nil
	}
	defer rows.Close()
	out := []TriggerMeta{}
	for rows.Next() {
		var name, typ, event string
		if err := rows.Scan(&name, &typ, &event); err != nil {
			return []TriggerMeta{}, nil
		}
		// 达梦的 TRIGGER_TYPE 形如 "BEFORE EACH ROW"，拆出时机
		timing := "AFTER"
		up := strings.ToUpper(typ)
		for _, t := range []string{"BEFORE", "AFTER", "INSTEAD OF"} {
			if strings.Contains(up, t) {
				timing = t
				break
			}
		}
		out = append(out, TriggerMeta{Name: name, Timing: timing, Event: strings.ToUpper(event)})
	}
	return out, rows.Err()
}

// Stats 返回实例信息与各模式容量。
//
// 全部取自元数据/动态视图，不扫描业务表：
//   - V$VERSION.BANNER          版本横幅
//   - V$INSTANCE               主机名、DB 版本号、构建号、启动时间（DATEDIFF 直接算秒）
//   - V$SESSIONS               当前会话数（≈ 连接数）
//   - SF_GET_PARA_VALUE(1,'MAX_SESSIONS')  最大会话数上限
//   - V$SYSSTAT 'sql executed count'       实例启动以来的 SQL 执行次数
//   - V$SQL_HISTORY            SQL 历史（滚动保留约 1 万条），按 TIME_USED 数慢查询
//   - DBA_SEGMENTS             各模式数据/索引/总占用
func (DMDialect) Stats(ctx context.Context, db *sql.DB, _ *conn.ConnConfig) (*ServerInfo, error) {
	out := &ServerInfo{Databases: []DatabaseStat{}}

	// 版本：V$VERSION 首行 banner（形如 "DM Database Server 64 V8"）
	var banner sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT BANNER FROM V$VERSION").Scan(&banner); err == nil {
		out.Version = strings.TrimSpace(firstLine(banner.String))
	}
	out.Hostname, out.Port = dmInstance(ctx, db)

	// 实例级：DB 版本 / 构建号 / 已运行秒数
	var (
		dbVersion    sql.NullString
		buildVersion sql.NullString
		uptime       sql.NullInt64
	)
	if err := db.QueryRowContext(ctx,
		"SELECT DB_VERSION, BUILD_VERSION, DATEDIFF(SS, START_TIME, SYSDATE) FROM V$INSTANCE",
	).Scan(&dbVersion, &buildVersion, &uptime); err == nil {
		out.UptimeSeconds = int64Ptr(uptime.Int64)
		comment := strings.TrimSpace(dbVersion.String)
		if b := strings.TrimSpace(buildVersion.String); b != "" {
			comment += " · " + b
		}
		out.VersionComment = strings.TrimSpace(comment)
	}

	// 连接数 / 上限、执行次数、慢查询。
	// 读不到时显式置 nil（前端显示 —），不要拿 0 冒充「真的没有」。
	if v, err := dmScalar(ctx, db, "SELECT COUNT(*) FROM V$SESSIONS"); err == nil {
		out.ThreadsConnected = int64Ptr(v)
	}
	if v, err := dmScalar(ctx, db, "SELECT SF_GET_PARA_VALUE(1, 'MAX_SESSIONS')"); err == nil {
		out.MaxConnections = int64Ptr(v)
	}
	if v, err := dmScalar(ctx, db,
		"SELECT STAT_VAL FROM V$SYSSTAT WHERE NAME = 'sql executed count'"); err == nil {
		out.Questions = int64Ptr(v)
	}
	if v, err := dmScalar(ctx, db,
		fmt.Sprintf("SELECT COUNT(*) FROM V$SQL_HISTORY WHERE TIME_USED >= %d", dmSlowQueryThreshold),
	); err == nil {
		out.SlowQueries = int64Ptr(v)
	}

	// 模式容量：以「模式清单」为主表左连 DBA_SEGMENTS，保证与结构树里的模式集合一致
	// （没有段的空模式也要列出来，否则概览的模式数与左树对不上）。
	//
	// 表数单独从 DBA_TABLES 数：分区表在 DBA_SEGMENTS 里是一堆按分区命名的段，
	// 按段名去重会把 1 张分区表数成十几张。
	segQuery := `SELECT S.NAME,
       COALESCE(SUM(CASE WHEN G.SEGMENT_TYPE IN ('TABLE','TABLE PARTITION') THEN G.BYTES ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN G.SEGMENT_TYPE LIKE 'INDEX%' THEN G.BYTES ELSE 0 END), 0),
       COALESCE(SUM(G.BYTES), 0),
       (SELECT COUNT(*) FROM DBA_TABLES T WHERE T.OWNER = S.NAME)
FROM (
    SELECT USERNAME AS NAME FROM DBA_USERS
    UNION
    SELECT NAME FROM SYSOBJECTS WHERE TYPE$ = 'SCH'
) S
LEFT JOIN DBA_SEGMENTS G ON G.OWNER = S.NAME
WHERE S.NAME NOT IN (` + quoteList(dmSystemSchemas) + `)
GROUP BY S.NAME
ORDER BY S.NAME`
	rows, err := db.QueryContext(ctx, segQuery)
	if err != nil {
		return out, nil // 权限不足时只返回版本，不报错
	}
	defer rows.Close()
	for rows.Next() {
		var (
			owner             string
			dataSize, idxSize sql.NullInt64
			total, tables     sql.NullInt64
		)
		if err := rows.Scan(&owner, &dataSize, &idxSize, &total, &tables); err != nil {
			break
		}
		out.Databases = append(out.Databases, DatabaseStat{
			Name:      owner,
			Tables:    tables.Int64,
			DataSize:  dataSize.Int64,
			IndexSize: idxSize.Int64,
			TotalSize: total.Int64,
		})
	}
	return out, nil
}

// Paginate 达梦支持 LIMIT ... OFFSET ...（DM8 兼容）。
func (DMDialect) Paginate(query string, offset, limit int) string {
	return limitOffset(query, offset, limit)
}

// EscapeIdent 达梦用双引号引用标识符（大小写按定义原样保留）。
func (DMDialect) EscapeIdent(name string) string { return quoteIdent(name, `"`) }

// ---- 内部工具 ----

// quoteList 把字符串切片拼成 SQL 的 IN 列表（仅用于内置常量，不含用户输入）。
func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

// dmSchemaFilter 校验前端传来的「schema」是否真的是模式名。
//
// 达梦是「单实例单库 + 多模式」，没有 MySQL 那种「库 = schema」的一一对应：
// 前端沿用 MySQL 的调用习惯，常把库名（DAMENG）当 schema 传下来，直接拿去
// 过滤 DBA_TABLES.OWNER 只会得到空列表（结构树里每个模式都显示 0 就是这么来的）。
// 这里只认真正存在的模式名，其余一律按「不过滤」处理。
func dmSchemaFilter(ctx context.Context, db *sql.DB, schema string) string {
	if schema == "" {
		return ""
	}
	var n int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
    SELECT USERNAME AS NAME FROM DBA_USERS
    UNION
    SELECT NAME FROM SYSOBJECTS WHERE TYPE$ = 'SCH'
) WHERE NAME = ?`, schema).Scan(&n); err != nil {
		return schema // 判断不了就保持原行为，宁可少过滤也不放大权限
	}
	if n == 0 {
		return ""
	}
	return schema
}

// IsSchema 实现 dialect.SchemaChecker：用于「打开表数据」等直接拼 SQL 的路径，
// 避免把库名（DAMENG）当模式拼出「无效的模式名」错误。
func (DMDialect) IsSchema(ctx context.Context, db *sql.DB, name string) bool {
	if name == "" {
		return false
	}
	var n int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
    SELECT USERNAME AS NAME FROM DBA_USERS
    UNION
    SELECT NAME FROM SYSOBJECTS WHERE TYPE$ = 'SCH'
) WHERE NAME = ?`, name).Scan(&n); err != nil {
		return true // 判断不了就按原样放行，宁可报数据库自己的错
	}
	return n > 0
}

// dmScalar 取一条单值统计；查询失败（低权限账号读不到 V$ 视图）时返回 error，
// 由调用方决定是「拿不到」还是「真是 0」。
func dmScalar(ctx context.Context, db *sql.DB, query string, args ...any) (int64, error) {
	var v sql.NullInt64
	if err := db.QueryRowContext(ctx, query, args...).Scan(&v); err != nil {
		return 0, err
	}
	return v.Int64, nil
}

// dmSlowQueryThreshold 慢查询判定阈值（微秒）：V$SQL_HISTORY.TIME_USED 是微秒，
// 与 MySQL 的 long_query_time 默认值 1s 对齐。
const dmSlowQueryThreshold = 1_000_000

// dmInstance 取实例主机名与端口。
func dmInstance(ctx context.Context, db *sql.DB) (string, string) {
	var host, port sql.NullString
	_ = db.QueryRowContext(ctx, "SELECT HOST_NAME FROM V$INSTANCE").Scan(&host)
	_ = db.QueryRowContext(ctx, "SELECT SYS_CONTEXT('USERENV','INSTANCE_PORT')").Scan(&port)
	return host.String, port.String
}

// dmTypeExpr 由列元数据还原类型表达式（varchar(n) / numeric(p,s) / timestamp(n)）。
func dmTypeExpr(c ColumnMeta) string {
	t := strings.ToUpper(strings.TrimSpace(c.DataType))
	switch t {
	case "CHAR", "VARCHAR", "VARCHAR2", "NCHAR", "NVARCHAR2", "BINARY", "VARBINARY":
		if c.Length > 0 {
			return fmt.Sprintf("%s(%d)", t, c.Length)
		}
	case "NUMBER", "NUMERIC", "DECIMAL", "DEC":
		if c.Length > 0 && c.Scale > 0 {
			return fmt.Sprintf("DECIMAL(%d,%d)", c.Length, c.Scale)
		}
		if c.Length > 0 {
			return fmt.Sprintf("DECIMAL(%d)", c.Length)
		}
	case "TIMESTAMP", "TIME":
		if c.Scale > 0 {
			return fmt.Sprintf("%s(%d)", t, c.Scale)
		}
	}
	return t
}

// dmTableComment 取表注释。
func dmTableComment(ctx context.Context, db *sql.DB, schema, table string) string {
	var c sql.NullString
	_ = db.QueryRowContext(ctx,
		"SELECT COMMENTS FROM DBA_TAB_COMMENTS WHERE OWNER = ? AND TABLE_NAME = ?",
		schema, table).Scan(&c)
	return strings.TrimSpace(c.String)
}

// firstLine 取多行文本首行。
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}
