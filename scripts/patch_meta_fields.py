# -*- coding: utf-8 -*-
"""扩展 Dialect 元数据结构：索引类型/条件/原始定义、外键行为、表引擎/字符集/注释、列自增/生成列。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\dialect.go"
s = io.open(P, encoding="utf-8").read()

# TableMeta
s = s.replace(
    """type TableMeta struct {
	Schema  string `json:"schema"`
	Name    string `json:"name"`
	Type    string `json:"type"` // table / view
	Comment string `json:"comment,omitempty"`
	Rows    int64  `json:"rows"` // 估算行数（-1 表示未知）
}""",
    """type TableMeta struct {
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
}""",
    1,
)

# ColumnMeta
s = s.replace(
    """	// Length 字符/数字类型的长度（character_maximum_length / numeric_precision）
	Length int `json:"length"`
	// Scale 小数位数（numeric_scale）
	Scale int `json:"scale"`
}""",
    """	// Length 字符/数字类型的长度（character_maximum_length / numeric_precision）
	Length int `json:"length"`
	// Scale 小数位数（numeric_scale）
	Scale int `json:"scale"`
	// AutoIncrement 自增列（MySQL AUTO_INCREMENT / PG IDENTITY 或 nextval）
	AutoIncrement bool `json:"autoIncrement,omitempty"`
	// Generated 生成列表达式（GENERATED ALWAYS AS ...）
	Generated string `json:"generated,omitempty"`
}""",
    1,
)

# IndexMeta
s = s.replace(
    """	// Primary 是否为主键自动创建的索引（如 PG 的 xxx_pkey、MySQL 的 PRIMARY）
	Primary bool `json:"primary"`
}""",
    """	// Primary 是否为主键自动创建的索引（如 PG 的 xxx_pkey、MySQL 的 PRIMARY）
	Primary bool `json:"primary"`
	// Method 索引类型：btree / hash / gin / gist / brin（PG）、BTREE / HASH / FULLTEXT / SPATIAL（MySQL）
	Method string `json:"method,omitempty"`
	// Where 部分索引的条件表达式（PG）
	Where string `json:"where,omitempty"`
	// RawDef 原始索引定义（PG：pg_get_indexdef，含表达式/排序/WHERE，保真）
	RawDef string `json:"rawDef,omitempty"`
}""",
    1,
)

# ForeignKeyMeta
s = s.replace(
    """type ForeignKeyMeta struct {
	Name      string `json:"name"`
	Column    string `json:"column"`
	RefTable  string `json:"refTable"`
	RefColumn string `json:"refColumn"`
}""",
    """type ForeignKeyMeta struct {
	Name      string `json:"name"`
	Column    string `json:"column"`
	RefTable  string `json:"refTable"`
	RefColumn string `json:"refColumn"`
	// OnDelete / OnUpdate 级联行为：CASCADE / SET NULL / SET DEFAULT / RESTRICT / NO ACTION
	OnDelete string `json:"onDelete,omitempty"`
	OnUpdate string `json:"onUpdate,omitempty"`
}""",
    1,
)

# CheckMeta
s = s.replace(
    """type CheckMeta struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
}""",
    """type CheckMeta struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
	// NotValid 约束未校验存量数据（PG: NOT VALID）
	NotValid bool `json:"notValid,omitempty"`
}""",
    1,
)

# 外键动作映射（供各方言复用）
s = s.rstrip() + """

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
"""

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
