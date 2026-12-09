# -*- coding: utf-8 -*-
"""DDL 生成使用 RawType / Collation / OnUpdate 以及表级 Engine/Charset/RowFormat。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

# 1) ColumnChange 加字段
s = s.replace(
    """	Default    *string `json:"default,omitempty"`
	Comment    string  `json:"comment,omitempty"`
}""",
    """	Default    *string `json:"default,omitempty"`
	Comment    string  `json:"comment,omitempty"`
	// RawType 原始类型（MySQL column_type，含 unsigned / 显示宽度），优先于 Type+Length
	RawType string `json:"rawType,omitempty"`
	// Collation 列级排序规则
	Collation string `json:"collation,omitempty"`
	// OnUpdate 自动更新表达式（MySQL：CURRENT_TIMESTAMP）
	OnUpdate string `json:"onUpdate,omitempty"`
}""",
    1,
)

# 2) TableAlterReq 加表级选项
s = s.replace(
    """	Create  bool    `json:"create"`
	Comment *string `json:"comment"`""",
    """	Create  bool    `json:"create"`
	Comment *string `json:"comment"`
	// 以下仅 Create 时使用（MySQL 表选项）
	Engine    string `json:"engine,omitempty"`
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
	RowFormat string `json:"rowFormat,omitempty"`""",
    1,
)

# 3) typeExpr 优先 RawType
OLD_TE = """func typeExpr(c ColumnChange) string {
	s := strings.ToLower(strings.TrimSpace(c.Type))
	if c.Length > 0 && lengthTypes[s] {"""
NEW_TE = """func typeExpr(c ColumnChange) string {
	// RawType 是数据库给出的完整类型定义（如 "int unsigned" / "varchar(20)"），优先使用
	if c.RawType != "" {
		out := c.RawType
		if c.Collation != "" {
			out += " COLLATE " + c.Collation
		}
		return out
	}
	s := strings.ToLower(strings.TrimSpace(c.Type))
	if c.Length > 0 && lengthTypes[s] {"""
assert OLD_TE in s, "typeExpr 未匹配"
s = s.replace(OLD_TE, NEW_TE, 1)

# 4) ON UPDATE 表达式
s = s.replace(
    """func nullableExpr(n bool) string {""",
    """// onUpdateExpr MySQL 的 ON UPDATE（其它方言忽略）。
func onUpdateExpr(c ColumnChange) string {
	if c.OnUpdate == "" {
		return ""
	}
	return " ON UPDATE " + c.OnUpdate
}

func nullableExpr(n bool) string {""",
    1,
)

# 5) CREATE TABLE 末尾拼表选项
s = s.replace(
    """		out = append(out, fmt.Sprintf("CREATE TABLE %s (\\n  %s\\n)", tbl, strings.Join(defs, ",\\n  ")))""",
    """		createSQL := fmt.Sprintf("CREATE TABLE %s (\\n  %s\\n)", tbl, strings.Join(defs, ",\\n  "))
		if isMySQL {
			if req.Engine != "" {
				createSQL += " ENGINE=" + req.Engine
			}
			if req.Charset != "" {
				createSQL += " DEFAULT CHARSET=" + req.Charset
			}
			if req.Collation != "" {
				createSQL += " COLLATE=" + req.Collation
			}
			if req.RowFormat != "" {
				createSQL += " ROW_FORMAT=" + req.RowFormat
			}
		}
		out = append(out, createSQL)""",
    1,
)

# 6) 列定义追加 ON UPDATE（CREATE 分支与 ADD/MODIFY 分支）
s = s.replace(
    """			d := quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)""",
    """			d := quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default) + onUpdateExpr(c)""",
    1,
)
s = s.replace(
    """		s := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s%s",
			tbl, quote(typ, c.Name), typeExpr(c), nullableExpr(c.Nullable), defaultExpr(c.Default))""",
    """		s := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s%s%s",
			tbl, quote(typ, c.Name), typeExpr(c), nullableExpr(c.Nullable), defaultExpr(c.Default), onUpdateExpr(c))""",
    1,
)
s = s.replace(
    """			s := fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s %s%s%s",
				tbl, quote(typ, c.Name), typeExpr(c), nullableExpr(c.Nullable), defaultExpr(c.Default))""",
    """			s := fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s %s%s%s%s",
				tbl, quote(typ, c.Name), typeExpr(c), nullableExpr(c.Nullable), defaultExpr(c.Default), onUpdateExpr(c))""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)

# ================= snapshot.go =================
P2 = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s2 = io.open(P2, encoding="utf-8").read()

s2 = s2.replace(
    """type TableDefinition struct {
	Schema      string             `json:"schema"`
	Table       string             `json:"table"`
	DBType      string             `json:"dbType"`
	Comment     string             `json:"comment,omitempty"`""",
    """type TableDefinition struct {
	Schema      string             `json:"schema"`
	Table       string             `json:"table"`
	DBType      string             `json:"dbType"`
	Comment     string             `json:"comment,omitempty"`
	Engine      string             `json:"engine,omitempty"`
	Charset     string             `json:"charset,omitempty"`
	Collation   string             `json:"collation,omitempty"`
	RowFormat   string             `json:"rowFormat,omitempty"`""",
    1,
)

# 列：用 RawType 优先，并带 Collation/OnUpdate
s2 = s2.replace(
    """	for i, c := range cols {
		spec := parseColumnMetaType(c.DataType)
		if c.Length > 0 {
			spec.Length = c.Length
		}
		if c.Scale > 0 {
			spec.Scale = c.Scale
		}
		def.Columns = append(def.Columns, ColumnChange{
			Index:      i,
			Action:     ActionAdd,
			Name:       c.Name,
			Type:       spec.Type,
			Length:     spec.Length,
			Scale:      spec.Scale,
			Nullable:   c.Nullable,
			PrimaryKey: c.PrimaryKey,
			Default:    nilIfEmpty(c.Default),
			Comment:    c.Comment,
		})
	}""",
    """	for i, c := range cols {
		spec := parseColumnMetaType(c.DataType)
		if c.Length > 0 {
			spec.Length = c.Length
		}
		if c.Scale > 0 {
			spec.Scale = c.Scale
		}
		def.Columns = append(def.Columns, ColumnChange{
			Index:      i,
			Action:     ActionAdd,
			Name:       c.Name,
			Type:       spec.Type,
			Length:     spec.Length,
			Scale:      spec.Scale,
			Nullable:   c.Nullable,
			PrimaryKey: c.PrimaryKey,
			Default:    nilIfEmpty(c.Default),
			Comment:    c.Comment,
			RawType:    c.RawType,
			Collation:  c.Collation,
			OnUpdate:   c.OnUpdate,
		})
	}""",
    1,
)

# 索引：带 SubParts / Expressions
s2 = s2.replace(
    """			def.Indexes = append(def.Indexes, IndexChange{
				Index:   i,
				Action:  ActionAdd,
				Name:    ix.Name,
				Columns: ix.Columns,
				Unique:  ix.Unique,
			})""",
    """			def.Indexes = append(def.Indexes, IndexChange{
				Index:       i,
				Action:      ActionAdd,
				Name:        ix.Name,
				Columns:     ix.Columns,
				Unique:      ix.Unique,
				Method:      ix.Method,
				Where:       ix.Where,
				RawDef:      ix.RawDef,
				SubParts:    ix.SubParts,
				Expressions: ix.Expressions,
			})""",
    1,
)

# DefinitionToDDL 带上表选项
s2 = s2.replace(
    """	req := &TableAlterReq{
		Schema: def.Schema,
		Table:  def.Table,
		Create: true,
	}""",
    """	req := &TableAlterReq{
		Schema:    def.Schema,
		Table:     def.Table,
		Create:    true,
		Engine:    def.Engine,
		Charset:   def.Charset,
		Collation: def.Collation,
		RowFormat: def.RowFormat,
	}""",
    1,
)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
