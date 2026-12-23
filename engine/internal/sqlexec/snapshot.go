package sqlexec

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"omni-console/engine/internal/conn"
)

// TableDefinition 表结构快照（以 JSON 形式存入 ddl_history）。
// 需要 DDL 时由 DefinitionToDDL 按数据库类型现场拼接。
type TableDefinition struct {
	Schema      string             `json:"schema"`
	Table       string             `json:"table"`
	DBType      string             `json:"dbType"`
	Comment     string             `json:"comment,omitempty"`
	Engine      string             `json:"engine,omitempty"`
	Charset     string             `json:"charset,omitempty"`
	Collation   string             `json:"collation,omitempty"`
	RowFormat   string             `json:"rowFormat,omitempty"`
	Columns     []ColumnChange     `json:"columns"`
	Indexes     []IndexChange      `json:"indexes"`
	ForeignKeys []ForeignKeyChange `json:"foreignKeys"`
	Checks      []CheckChange      `json:"checks"`
}

// SnapshotTable 采集当前表结构的结构化快照。
// schema 为空时由方言回退默认；database 为空表示用连接默认库。
func (e *Executor) SnapshotTable(
	ctx context.Context, cfg *conn.ConnConfig, schema, table string,
) (*TableDefinition, error) {
	def := &TableDefinition{
		Schema:      schema,
		Table:       table,
		DBType:      string(cfg.Type),
		Columns:     []ColumnChange{},
		Indexes:     []IndexChange{},
		ForeignKeys: []ForeignKeyChange{},
		Checks:      []CheckChange{},
	}

	// 表级选项（引擎/字符集/行格式/表注释）：MySQL 重建时必须带上
	if tables, terr := e.Tables(ctx, cfg, schema); terr == nil {
		for _, t := range tables {
			if t.Name != table {
				continue
			}
			def.Engine = t.Engine
			def.Charset = t.Charset
			def.Collation = t.Collation
			def.RowFormat = t.RowFormat
			def.Comment = t.Comment
			break
		}
	}

	// 列级字符集/排序与表级一致时，MySQL 的 SHOW CREATE TABLE 会省略；
	// 这里同样省略，避免重建 DDL 出现多余子句。
	cols, err := e.Columns(ctx, cfg, schema, table)
	if err != nil {
		return nil, err
	}
	for i, c := range cols {
		spec := parseColumnMetaType(c.DataType)
		if c.Length > 0 {
			spec.Length = c.Length
		}
		if c.Scale > 0 {
			spec.Scale = c.Scale
		}
		// 注意：MySQL 省略列级 charset 的规则取决于服务器默认值，
		// 因此这里始终显式写出（语义等价且更安全）。
		colCollation := c.Collation
		colCharset := c.Charset

		// ClickHouse 的 default_expression 本身已是可直接内联的 SQL 表达式（字符串带引号、函数带括号），
		// 不能再按 MySQL/PG 的规则二次加引号或按数值类型判断。
		defVal := normalizeDefault(c.DataType, c.Default)
		if cfg.Type == conn.TypeClickHouse {
			defVal = nilIfEmpty(c.Default)
		}
		def.Columns = append(def.Columns, ColumnChange{
			Index:         i,
			Action:        ActionAdd,
			Name:          c.Name,
			Type:          spec.Type,
			Length:        spec.Length,
			Scale:         spec.Scale,
			Nullable:      c.Nullable,
			PrimaryKey:    c.PrimaryKey,
			Default:       defVal,
			Comment:       c.Comment,
			RawType:       c.RawType,
			Collation:     colCollation,
			Charset:       colCharset,
			OnUpdate:      c.OnUpdate,
			AutoIncrement: c.AutoIncrement,
			PKDesc:        c.PKDesc,
		})
	}

	if ixs, err := e.Indexes(ctx, cfg, schema, table); err == nil {
		for i, ix := range ixs {
			if ix.Primary {
				continue // 主键由 columns.primaryKey 表达
			}
			def.Indexes = append(def.Indexes, IndexChange{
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
				Comment:     ix.Comment,
			})
		}
	}

	if fks, err := e.ForeignKeys(ctx, cfg, schema, table); err == nil {
		for i, fk := range fks {
			def.ForeignKeys = append(def.ForeignKeys, ForeignKeyChange{
				Index:     i,
				Action:    ActionAdd,
				Name:      fk.Name,
				Column:    fk.Column,
				RefTable:  fk.RefTable,
				RefColumn: fk.RefColumn,
				OnDelete:  fk.OnDelete,
				OnUpdate:  fk.OnUpdate,
			})
		}
	}

	if cks, err := e.Checks(ctx, cfg, schema, table); err == nil {
		for i, ck := range cks {
			def.Checks = append(def.Checks, CheckChange{
				Index:      i,
				Action:     ActionAdd,
				Name:       ck.Name,
				Expression: ck.Expression,
			})
		}
	}

	return def, nil
}

// MarshalDefinition 序列化为 JSON 文本（空定义返回空串）。
func MarshalDefinition(def *TableDefinition) string {
	if def == nil {
		return ""
	}
	b, err := json.Marshal(def)
	if err != nil {
		return ""
	}
	return string(b)
}

// UnmarshalDefinition 解析 JSON 文本。
func UnmarshalDefinition(s string) (*TableDefinition, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var def TableDefinition
	if err := json.Unmarshal([]byte(s), &def); err != nil {
		return nil, err
	}
	return &def, nil
}

// DefinitionToDDL 按数据库类型把结构快照拼成完整的建表语句。
func DefinitionToDDL(typ conn.ConnType, def *TableDefinition) (string, error) {
	if def == nil {
		return "", nil
	}
	req := &TableAlterReq{
		Schema:    def.Schema,
		Table:     def.Table,
		Create:    true,
		Engine:    def.Engine,
		Charset:   def.Charset,
		Collation: def.Collation,
		RowFormat: def.RowFormat,
	}
	for _, c := range def.Columns {
		c.Action = ActionAdd
		req.Columns = append(req.Columns, c)
	}
	for _, x := range def.Indexes {
		x.Action = ActionAdd
		req.Indexes = append(req.Indexes, x)
	}
	for _, fk := range def.ForeignKeys {
		fk.Action = ActionAdd
		req.ForeignKeys = append(req.ForeignKeys, fk)
	}
	for _, ck := range def.Checks {
		ck.Action = ActionAdd
		req.Checks = append(req.Checks, ck)
	}
	if def.Comment != "" {
		c := def.Comment
		req.Comment = &c
	}

	stmts, err := BuildAlterStatements(typ, req)
	if err != nil {
		return "", fmt.Errorf("生成 DDL 失败: %w", err)
	}
	return strings.Join(stmts, ";\n"), nil
}

// parseColumnMetaType 把 "character varying" / "timestamp without time zone" 归一为可拼接的类型名。
func parseColumnMetaType(raw string) ColumnChange {
	s := strings.ToLower(strings.TrimSpace(raw))
	// 去掉可能带上的长度，例如 "varchar(90)"
	if i := strings.Index(s, "("); i > 0 {
		s = s[:i]
	}
	alias := map[string]string{
		"character varying":           "varchar",
		"character":                   "char",
		"integer":                     "int",
		"double precision":            "double",
		"numeric":                     "decimal",
		"timestamp without time zone": "timestamp",
		"timestamp with time zone":    "timestamptz",
		"time without time zone":      "time",
		"time with time zone":         "timetz",
		"boolean":                     "boolean",
		"jsonb":                       "json",
		// 达梦（Oracle 风格类型名）
		"number":        "decimal",
		"varchar2":      "varchar",
		"nvarchar2":     "nvarchar",
		"binary_float":  "float",
		"binary_double": "double",
	}
	if a, ok := alias[s]; ok {
		s = a
	}
	return ColumnChange{Type: s}
}

// numericTypes / timeTypes 用于判断默认值是否需要加引号。
var numericTypes = map[string]bool{
	"tinyint": true, "smallint": true, "mediumint": true, "int": true,
	"integer": true, "bigint": true, "decimal": true, "numeric": true,
	"float": true, "double": true, "real": true, "bit": true, "serial": true,
}

var timeTypes = map[string]bool{
	"date": true, "datetime": true, "timestamp": true, "time": true, "year": true,
}

// normalizeDefault 把 information_schema 返回的默认值还原成可直接内联到 DDL 的形式。
//   - 数值列：原样（0、1、1.5）
//   - 时间列且为函数：原样（CURRENT_TIMESTAMP / now()）
//   - 其它：加单引号并转义（'RUNNING'、”）
func normalizeDefault(dataType, raw string) *string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	dt := strings.ToLower(strings.TrimSpace(dataType))
	if i := strings.Index(dt, "("); i > 0 {
		dt = dt[:i]
	}

	up := strings.ToUpper(strings.TrimSpace(raw))
	if strings.Contains(up, "CURRENT_TIMESTAMP") || strings.HasSuffix(up, "()") {
		return &raw // 函数默认值，原样
	}
	if numericTypes[dt] {
		return &raw // 数值，原样
	}
	if timeTypes[dt] && (up == "CURRENT_DATE" || up == "CURRENT_TIME") {
		return &raw
	}

	// 字符串类：去掉可能已有的外层引号再统一加
	plain := strings.TrimSpace(raw)
	if len(plain) >= 2 && ((plain[0] == '\'' && plain[len(plain)-1] == '\'') ||
		(plain[0] == '"' && plain[len(plain)-1] == '"')) {
		plain = plain[1 : len(plain)-1]
	}
	quoted := "'" + strings.ReplaceAll(plain, "'", "''") + "'"
	return &quoted
}

func nilIfEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}
