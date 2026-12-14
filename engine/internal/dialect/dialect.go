// Package dialect 定义数据库方言适配接口，统一屏蔽 MySQL/PG 协议族与国产库的元数据差异。
package dialect

import (
	"context"
	"database/sql"

	"omni-console/engine/internal/conn"
)

// TableMeta 表/视图元数据。
type TableMeta struct {
	Schema  string `json:"schema"`
	Name    string `json:"name"`
	Type    string `json:"type"` // table / view
	Comment string `json:"comment,omitempty"`
	Rows    int64  `json:"rows"` // 估算行数（-1 表示未知）
	// Engine 存储引擎（MySQL：InnoDB / MyISAM；PG 为空）
	Engine string `json:"engine,omitempty"`
	// Charset 字符集（MySQL 从 collation 推导；PG 为空）
	Charset string `json:"charset,omitempty"`
	// Collation 排序规则
	Collation string `json:"collation,omitempty"`
	// RowFormat 行格式（MySQL：DYNAMIC / COMPACT / REDUNDANT）
	RowFormat string `json:"rowFormat,omitempty"`
	// AutoIncrement 自增当前值（MySQL）
	AutoIncrement int64 `json:"autoIncrement,omitempty"`
}

// ColumnMeta 列元数据。
type ColumnMeta struct {
	Name       string `json:"name"`
	DataType   string `json:"dataType"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
	Default    string `json:"default,omitempty"`
	Comment    string `json:"comment,omitempty"`
	// Length 字符/数字类型的长度（character_maximum_length / numeric_precision）
	Length int `json:"length"`
	// Scale 小数位数（numeric_scale）
	Scale int `json:"scale"`
	// AutoIncrement 自增列（MySQL AUTO_INCREMENT / PG IDENTITY 或 nextval）
	AutoIncrement bool `json:"autoIncrement,omitempty"`
	// Generated 生成列表达式（GENERATED ALWAYS AS ...）
	Generated string `json:"generated,omitempty"`
	// RawType 原始列类型（MySQL column_type，含 unsigned / zerofill / 显示宽度）
	RawType string `json:"rawType,omitempty"`
	// Collation 列级排序规则（与表级不同时才有意义）
	Collation string `json:"collation,omitempty"`
	// Charset 列级字符集（MySQL character_set_name）
	Charset string `json:"charset,omitempty"`
	// OnUpdate 自动更新表达式（MySQL：CURRENT_TIMESTAMP）
	OnUpdate string `json:"onUpdate,omitempty"`
	// PKDesc 主键列是否降序（MySQL 8：PRIMARY KEY (col DESC)）
	PKDesc bool `json:"pkDesc,omitempty"`
}

// IndexMeta 索引元数据。
type IndexMeta struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique"`
	// Primary 是否为主键自动创建的索引（如 PG 的 xxx_pkey、MySQL 的 PRIMARY）
	Primary bool `json:"primary"`
	// Method 索引类型：btree / hash / gin / gist / brin（PG）、BTREE / HASH / FULLTEXT / SPATIAL（MySQL）
	Method string `json:"method,omitempty"`
	// Where 部分索引的条件表达式（PG）
	Where string `json:"where,omitempty"`
	// RawDef 原始索引定义（PG：pg_get_indexdef，含表达式/排序/WHERE，保真）
	RawDef string `json:"rawDef,omitempty"`
	// SubParts 前缀索引长度（MySQL sub_part；0 表示整列）
	SubParts []int `json:"subParts,omitempty"`
	// Expressions 表达式索引的表达式（MySQL 8.0.13+）
	Expressions []string `json:"expressions,omitempty"`
	// Comment 索引注释（MySQL index_comment）
	Comment string `json:"comment,omitempty"`
}

// ProcedureMeta 存储过程/函数元数据。
type ProcedureMeta struct {
	Name string `json:"name"`
	Type string `json:"type"` // PROCEDURE / FUNCTION
}

// ForeignKeyMeta 外键元数据。
type ForeignKeyMeta struct {
	Name      string `json:"name"`
	Column    string `json:"column"`
	RefTable  string `json:"refTable"`
	RefColumn string `json:"refColumn"`
	// OnDelete / OnUpdate 级联行为：CASCADE / SET NULL / SET DEFAULT / RESTRICT / NO ACTION
	OnDelete string `json:"onDelete,omitempty"`
	OnUpdate string `json:"onUpdate,omitempty"`
}

// CheckMeta 检查约束元数据。
type CheckMeta struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
	// NotValid 约束未校验存量数据（PG: NOT VALID）
	NotValid bool `json:"notValid,omitempty"`
}

// TriggerMeta 触发器元数据。
type TriggerMeta struct {
	Name   string `json:"name"`
	Timing string `json:"timing"` // BEFORE / AFTER / INSTEAD OF
	Event  string `json:"event"`  // INSERT / UPDATE / DELETE
}

// DatabaseStat 单个库的容量统计（元数据，非精确扫描）。
type DatabaseStat struct {
	Name      string `json:"name"`
	Tables    int64  `json:"tables"`
	DataSize  int64  `json:"dataSize"`  // 字节
	IndexSize int64  `json:"indexSize"` // 字节
	TotalSize int64  `json:"totalSize"` // 字节
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
}

// ServerInfo 服务端信息（实例级 + 各库容量）。
//
// 数值指标用指针：nil 表示「这个方言/账号拿不到」（前端显示 —），
// 0 是真实值（例如慢查询确实 0 条）。用 omitempty + 指针才分得清两者。
type ServerInfo struct {
	Version          string         `json:"version"`
	VersionComment   string         `json:"versionComment,omitempty"`
	Hostname         string         `json:"hostname,omitempty"`
	Port             string         `json:"port,omitempty"`
	Socket           string         `json:"socket,omitempty"`
	UptimeSeconds    *int64         `json:"uptimeSeconds,omitempty"`
	ThreadsConnected *int64         `json:"threadsConnected,omitempty"`
	MaxConnections   *int64         `json:"maxConnections,omitempty"`
	Questions        *int64         `json:"questions,omitempty"`
	SlowQueries      *int64         `json:"slowQueries,omitempty"`
	BufferPoolSize   *int64         `json:"bufferPoolSize,omitempty"` // 字节
	Charset          string         `json:"charset,omitempty"`
	Collation        string         `json:"collation,omitempty"`
	Databases        []DatabaseStat `json:"databases"`
}

// int64Ptr 取指针，用于区分「拿不到」与「值就是 0」。
func int64Ptr(v int64) *int64 { return &v }

// SchemaChecker 由「库和模式不是一回事」的方言实现（如达梦：一个实例一个库、
// 库下挂多个模式）。前端习惯把库名当 schema 传下来，拼进 SQL 会报
// 「无效的模式名」，所以这类方言要能回答「这个名字到底是不是模式」。
type SchemaChecker interface {
	// IsSchema 判断 name 是否为本实例真实存在的模式名。
	IsSchema(ctx context.Context, db *sql.DB, name string) bool
}

// SchemaFor 把前端传来的 schema 归一化成可安全拼进 SQL 的值：
// 实现了 SchemaChecker 且名字不是真实模式时返回空串（= 不限定模式）。
func SchemaFor(ctx context.Context, d Dialect, db *sql.DB, schema string) string {
	if schema == "" {
		return ""
	}
	if chk, ok := d.(SchemaChecker); ok && !chk.IsSchema(ctx, db, schema) {
		return ""
	}
	return schema
}

// Dialect 数据库方言适配接口。
// MySQL 协议族、PostgreSQL 协议族复用同一驱动，达梦等专用协议注册独立实现。
type Dialect interface {
	// ID 返回方言标识，与 conn.ConnType 对应。
	ID() conn.ConnType
	// Open 建立底层 *sql.DB 连接池。
	Open(cfg *conn.ConnConfig) (*sql.DB, error)
	// Databases 列出可用数据库。
	Databases(ctx context.Context, db *sql.DB) ([]string, error)
	// Schemas 列出 schema（PG 类），MySQL 类可返回空。
	Schemas(ctx context.Context, db *sql.DB) ([]string, error)
	// Tables 列出指定 schema 下的表/视图。
	Tables(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error)
	// Columns 列出指定表的列信息。
	Columns(ctx context.Context, db *sql.DB, schema, table string) ([]ColumnMeta, error)
	// TableDDL 返回建表语句。
	TableDDL(ctx context.Context, db *sql.DB, schema, table string) (string, error)
	// Views 列出视图。
	Views(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error)
	// MaterializedViews 列出物化视图（PG）；其它方言返回空
	MaterializedViews(ctx context.Context, db *sql.DB, schema string) ([]TableMeta, error)
	// Indexes 列出表的索引。
	Indexes(ctx context.Context, db *sql.DB, schema, table string) ([]IndexMeta, error)
	// Procedures 列出存储过程/函数。
	Procedures(ctx context.Context, db *sql.DB, schema string) ([]ProcedureMeta, error)
	// ForeignKeys 列出表的外键。
	ForeignKeys(ctx context.Context, db *sql.DB, schema, table string) ([]ForeignKeyMeta, error)
	// Checks 列出表的检查约束。
	Checks(ctx context.Context, db *sql.DB, schema, table string) ([]CheckMeta, error)
	// Triggers 列出表的触发器。
	Triggers(ctx context.Context, db *sql.DB, schema, table string) ([]TriggerMeta, error)
	// Stats 返回服务端版本与各库容量统计（估算，走元数据）。
	// 部分数据库（如 PostgreSQL）需要逐库建立连接才能统计表级信息，故传入 cfg。
	Stats(ctx context.Context, db *sql.DB, cfg *conn.ConnConfig) (*ServerInfo, error)
	// Paginate 对查询改写为分页 SQL。
	Paginate(query string, offset, limit int) string
	// EscapeIdent 对标识符加引用。
	EscapeIdent(name string) string
}

// FKActionPG 把 PostgreSQL 的 confdeltype / confupdtype 单字符转为可读动作。
func FKActionPG(code string) string {
	switch code {
	case "c":
		return "CASCADE"
	case "n":
		return "SET NULL"
	case "d":
		return "SET DEFAULT"
	case "r":
		return "RESTRICT"
	default: // "a" = NO ACTION
		return ""
	}
}
