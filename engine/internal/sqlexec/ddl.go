package sqlexec

import (
	"fmt"
	"regexp"
	"strings"

	"omni-console/engine/internal/conn"
)

// 操作类型。
const (
	ActionAdd    = "add"
	ActionModify = "modify"
	ActionDrop   = "drop"
)

// ColumnChange 字段变更。
type ColumnChange struct {
	Index      int     `json:"index"`
	Action     string  `json:"action"` // add / modify / drop
	Name       string  `json:"name"`
	OldName    string  `json:"oldName,omitempty"` // modify 时可改名
	Type       string  `json:"type,omitempty"`
	Length     int     `json:"length,omitempty"`
	Scale      int     `json:"scale,omitempty"`
	Nullable   bool    `json:"nullable"`
	PrimaryKey bool    `json:"primaryKey,omitempty"`
	Default    *string `json:"default,omitempty"`
	Comment    string  `json:"comment,omitempty"`
	// RawType 原始类型（MySQL column_type，含 unsigned / 显示宽度），优先于 Type+Length
	RawType string `json:"rawType,omitempty"`
	// Collation 列级排序规则
	Collation string `json:"collation,omitempty"`
	// Charset 列级字符集
	Charset string `json:"charset,omitempty"`
	// AutoIncrement 自增列（MySQL AUTO_INCREMENT / PG IDENTITY）
	AutoIncrement bool `json:"autoIncrement,omitempty"`
	// PKDesc 主键列降序
	PKDesc bool `json:"pkDesc,omitempty"`
	// OnUpdate 自动更新表达式（MySQL：CURRENT_TIMESTAMP）
	OnUpdate string `json:"onUpdate,omitempty"`
}

// IndexChange 索引变更。
type IndexChange struct {
	Index   int      `json:"index"`
	Action  string   `json:"action"` // add / drop
	Name    string   `json:"name"`
	Columns []string `json:"columns,omitempty"`
	Unique  bool     `json:"unique,omitempty"`
	// Method 索引类型（btree / gin / BTREE …）
	Method string `json:"method,omitempty"`
	// Where 部分索引条件（PG）
	Where string `json:"where,omitempty"`
	// RawDef 原始索引定义（PG：pg_get_indexdef）
	RawDef string `json:"rawDef,omitempty"`
	// SubParts 前缀长度（MySQL sub_part；0 表示整列）
	SubParts []int `json:"subParts,omitempty"`
	// Expressions 表达式索引
	Expressions []string `json:"expressions,omitempty"`
	// Comment 索引注释（MySQL）
	Comment string `json:"comment,omitempty"`
}

// ForeignKeyChange 外键变更。
type ForeignKeyChange struct {
	Index     int    `json:"index"`
	Action    string `json:"action"`
	Name      string `json:"name"`
	Column    string `json:"column,omitempty"`
	RefTable  string `json:"refTable,omitempty"`
	RefColumn string `json:"refColumn,omitempty"`
	OnDelete  string `json:"onDelete,omitempty"`
	OnUpdate  string `json:"onUpdate,omitempty"`
}

// CheckChange 检查约束变更。
type CheckChange struct {
	Index      int    `json:"index"`
	Action     string `json:"action"`
	Name       string `json:"name"`
	Expression string `json:"expression,omitempty"`
}

// TriggerChange 触发器变更（仅支持删除）。
type TriggerChange struct {
	Index  int    `json:"index"`
	Action string `json:"action"`
	Name   string `json:"name"`
}

// TableAlterReq 表结构变更请求（统一数组 + action 语义）。
type TableAlterReq struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
	// Create 为 true 时生成 CREATE TABLE（字段取自 columns 中的 add）
	Create  bool    `json:"create"`
	Comment *string `json:"comment"`
	// 以下仅 Create 时使用（MySQL 表选项）
	Engine    string `json:"engine,omitempty"`
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
	RowFormat string `json:"rowFormat,omitempty"`

	Columns     []ColumnChange     `json:"columns"`
	Indexes     []IndexChange      `json:"indexes"`
	ForeignKeys []ForeignKeyChange `json:"foreignKeys"`
	Checks      []CheckChange      `json:"checks"`
	Triggers    []TriggerChange    `json:"triggers"`
}

// 标识符允许中文、连字符、空格等（MySQL 库名/约束名常见）；
// 安全性由 quote() 的引号转义保证，这里只排除控制字符与语句分隔符。
var identRe = regexp.MustCompile("^[^\x00-\x1f`\";\\\\/]+$")

var typeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_ ]*$`)

// 默认值允许除控制字符与反斜杠外的字符：字符串值已由 normalizeDefault
// 统一加引号，引号内特殊字符（#、/、空格等）是安全的。
var defaultRe = regexp.MustCompile("^[^\\x00-\\x1f\\\\]+$")

func checkIdent(kind, v string) error {
	if !identRe.MatchString(v) {
		return fmt.Errorf("%s 含非法字符: %q", kind, v)
	}
	return nil
}

func checkType(v string) error {
	if !typeRe.MatchString(v) {
		return fmt.Errorf("字段类型非法: %q", v)
	}
	return nil
}

func checkDefault(v string) error {
	if !defaultRe.MatchString(v) {
		return fmt.Errorf("默认值含非法字符: %q", v)
	}
	return nil
}

func quote(typ conn.ConnType, name string) string {
	if typ == conn.TypeMySQL || typ == conn.TypeClickHouse {
		// 反引号内用双反引号转义，避免拼接注入
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	// 双引号内用双写转义
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func qualified(typ conn.ConnType, schema, table string) string {
	if schema == "" {
		return quote(typ, table)
	}
	return quote(typ, schema) + "." + quote(typ, table)
}

// lengthTypes 支持 (n) / (n,m) 的类型；整数、布尔、文本等的长度位宽不可拼接。
var lengthTypes = map[string]bool{
	"varchar": true, "char": true, "nvarchar": true, "nchar": true,
	"character varying": true, "character": true, "varchar2": true,
	"decimal": true, "numeric": true, "dec": true,
	"time": true, "timestamp": true, "datetime": true, "timestamptz": true,
	"bit": true, "varbit": true, "binary": true, "varbinary": true,
}

// scaleTypes 支持 (n,m) 的类型。
var scaleTypes = map[string]bool{"decimal": true, "numeric": true, "dec": true}

func typeExpr(c ColumnChange) string {
	// RawType 是数据库给出的完整类型定义（如 "int unsigned" / "varchar(20)"），优先使用
	if c.RawType != "" {
		out := c.RawType
		if c.Charset != "" {
			out += " CHARACTER SET " + c.Charset
		}
		if c.Collation != "" {
			out += " COLLATE " + c.Collation
		}
		return out
	}
	s := strings.ToLower(strings.TrimSpace(c.Type))
	if c.Length > 0 && lengthTypes[s] {
		if c.Scale > 0 && scaleTypes[s] {
			return fmt.Sprintf("%s(%d,%d)", s, c.Length, c.Scale)
		}
		return fmt.Sprintf("%s(%d)", s, c.Length)
	}
	return s
}

func defaultExpr(v *string) string {
	if v == nil {
		return ""
	}
	d := strings.TrimSpace(*v)
	if d == "" {
		return ""
	}
	return " DEFAULT " + d
}

// autoIncExpr MySQL 的 AUTO_INCREMENT / 达梦的 IDENTITY（PG 走 serial/identity 语义由类型表达）。
func autoIncExpr(typ conn.ConnType, c ColumnChange) string {
	if !c.AutoIncrement {
		return ""
	}
	switch typ {
	case conn.TypeMySQL:
		return " AUTO_INCREMENT"
	case conn.TypeDM:
		return " IDENTITY(1, 1)"
	}
	return ""
}

// onUpdateExpr MySQL 的 ON UPDATE（其它方言忽略）。
func onUpdateExpr(c ColumnChange) string {
	if c.OnUpdate == "" {
		return ""
	}
	return " ON UPDATE " + c.OnUpdate
}

func nullableExpr(n bool) string {
	if n {
		return " NULL"
	}
	return " NOT NULL"
}

// sqlStr 把字符串字面量安全地嵌入 DDL：
// 单引号双写，换行/回车转义为 \n / \r（避免 DDL 出现多行）。
func sqlStr(s string) string {
	s = strings.ReplaceAll(s, "'", "''")
	s = strings.ReplaceAll(s, "\r\n", "\\r\\n")
	s = strings.ReplaceAll(s, "\r", "\\r")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return "'" + s + "'"
}
