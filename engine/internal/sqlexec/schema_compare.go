package sqlexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"omni-console/engine/internal/conn"
)

// SchemaSide 描述对比的一侧（连接/库/模式）。
type SchemaSide struct {
	ConnID   string `json:"connId"`
	ConnName string `json:"connName"`
	DBType   string `json:"dbType"`
	Database string `json:"database"`
	Schema   string `json:"schema"`
}

// SchemaCompareOptions 结构对比参数。
type SchemaCompareOptions struct {
	// Table 非空时仅比较该表（表级同步），忽略其他对象。
	Table     string `json:"table,omitempty"`
	DropExtra bool   `json:"dropExtra"`
}

// SchemaObjectDiff 一个对象的结构差异。
type SchemaObjectDiff struct {
	Key                string   `json:"key"`
	Kind               string   `json:"kind"` // table / view / routine / trigger / sequence
	Name               string   `json:"name"`
	SourceName         string   `json:"sourceName,omitempty"`
	TargetName         string   `json:"targetName,omitempty"`
	Action             string   `json:"action"` // add / drop / modify
	Detail             string   `json:"detail"`
	Details            []string `json:"details"`
	SourceDDL          string   `json:"sourceDdl,omitempty"`
	TargetDDL          string   `json:"targetDdl,omitempty"`
	DeploySQL          []string `json:"deploySql"`
	RollbackSQL        []string `json:"rollbackSql"`
	RenameCandidates   []string `json:"renameCandidates,omitempty"`
	Dependencies       []string `json:"dependencies"`
	Impacts            []string `json:"impacts"`
	Compatible         bool     `json:"compatible"`
	IncompatibleReason string   `json:"incompatibleReason,omitempty"`
}

// SchemaDeploymentReview 部署前审阅信息。
type SchemaDeploymentReview struct {
	TargetConnID   string   `json:"targetConnId"`
	TargetConnName string   `json:"targetConnName"`
	TargetDatabase string   `json:"targetDatabase"`
	TargetSchema   string   `json:"targetSchema"`
	StatementCount int      `json:"statementCount"`
	Transactional  bool     `json:"transactional"`
	HighRisk       bool     `json:"highRisk"`
	Warnings       []string `json:"warnings"`
	Statements     []string `json:"statements"`
	Rollback       []string `json:"rollbackStatements"`
}

// SchemaCompareSummary 对象差异汇总。
type SchemaCompareSummary struct {
	Total            int `json:"total"`
	Added            int `json:"added"`
	Modified         int `json:"modified"`
	Dropped          int `json:"dropped"`
	RenameCandidates int `json:"renameCandidates"`
	Incompatible     int `json:"incompatible"`
}

// SchemaCompareResult 全对象结构对比结果。
type SchemaCompareResult struct {
	Source     SchemaSide             `json:"source"`
	Target     SchemaSide             `json:"target"`
	Objects    []SchemaObjectDiff     `json:"objects"`
	Summary    SchemaCompareSummary   `json:"summary"`
	Deployment SchemaDeploymentReview `json:"deployment"`
	Warnings   []string               `json:"warnings"`
}

type schemaSnapshot struct {
	Type      conn.ConnType
	Tables    map[string]*TableDefinition
	Views     map[string]string
	Routines  map[string]string // key: kind:name
	Triggers  map[string]string // key: table.name
	Sequences map[string]bool
	Warnings  []string
}

func snapKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (e *Executor) collectSchemaSnapshot(ctx context.Context, cfg *conn.ConnConfig, schema string) (*schemaSnapshot, error) {
	snap := &schemaSnapshot{
		Type: cfg.Type, Tables: map[string]*TableDefinition{}, Views: map[string]string{},
		Routines: map[string]string{}, Triggers: map[string]string{}, Sequences: map[string]bool{},
	}
	listArg := cfg.Database
	if cfg.Type == conn.TypeDM && schema != "" {
		listArg = schema
	}
	metaList, err := e.Tables(ctx, cfg, listArg)
	if err != nil {
		return nil, fmt.Errorf("读取表清单失败: %w", err)
	}
	var tableNames []string
	for _, t := range metaList {
		if t.Type != "" && t.Type != "table" {
			continue
		}
		if cfg.Type == conn.TypePostgres && schema != "" && t.Schema != "" && !strings.EqualFold(t.Schema, schema) {
			continue
		}
		tableNames = append(tableNames, t.Name)
	}
	sort.Strings(tableNames)
	for _, name := range tableNames {
		def, derr := e.SnapshotTable(ctx, cfg, schema, name)
		if derr != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("读取表 %s 结构失败: %v", name, derr))
			continue
		}
		snap.Tables[snapKey(name)] = def
		// 触发器
		if triggers, terr := e.Triggers(ctx, cfg, schema, name); terr == nil {
			for _, tr := range triggers {
				key := snapKey(name) + "." + snapKey(tr.Name)
				meta := fmt.Sprintf("%s %s", tr.Timing, tr.Event)
				if defSQL := e.triggerDefinition(ctx, cfg, schema, name, tr.Name); defSQL != "" {
					meta = defSQL
				}
				snap.Triggers[key] = meta
			}
		}
	}
	// 视图
	viewDefs := e.viewDefinitionMap(ctx, cfg, schema)
	if views, verr := e.Views(ctx, cfg, schema); verr == nil {
		for _, v := range views {
			if cfg.Type == conn.TypePostgres && schema != "" && v.Schema != "" && !strings.EqualFold(v.Schema, schema) {
				continue
			}
			def := strings.TrimSpace(viewDefs[snapKey(v.Name)])
			if def == "" {
				// 兜底：尝试 SHOW CREATE VIEW / TableDDL（部分方言）
				if ddl, derr := e.TableDDL(ctx, cfg, schema, v.Name); derr == nil {
					def = strings.TrimSpace(ddl)
				}
			}
			snap.Views[snapKey(v.Name)] = def
		}
	} else if verr != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("读取视图清单失败: %v", verr))
	}
	// 函数 / 存储过程
	if procs, perr := e.Procedures(ctx, cfg, schema); perr == nil {
		routineDefs := e.routineDefinitionMap(ctx, cfg, schema)
		for _, p := range procs {
			kind := strings.ToLower(p.Type)
			if kind == "" {
				kind = "procedure"
			}
			key := kind + ":" + snapKey(p.Name)
			def := routineDefs[key]
			if def == "" {
				def = routineDefs[snapKey(p.Name)]
			}
			snap.Routines[key] = def
		}
	}
	// 序列（PG / 达梦尽力查询）
	for _, name := range e.sequenceNames(ctx, cfg, schema) {
		snap.Sequences[name] = true
	}
	return snap, nil
}

func (e *Executor) sequenceNames(ctx context.Context, cfg *conn.ConnConfig, schema string) []string {
	esc := strings.ReplaceAll(schema, "'", "''")
	var q string
	switch cfg.Type {
	case conn.TypePostgres:
		if schema == "" {
			schema = "public"
			esc = schema
		}
		q = fmt.Sprintf("SELECT sequence_name FROM information_schema.sequences WHERE sequence_schema = '%s' ORDER BY sequence_name", esc)
	case conn.TypeDM:
		q = fmt.Sprintf("SELECT SEQUENCE_NAME FROM ALL_SEQUENCES WHERE SEQUENCE_OWNER = '%s' ORDER BY SEQUENCE_NAME", esc)
	default:
		return nil
	}
	qr, err := e.Query(ctx, cfg, q, 0)
	if err != nil || qr == nil {
		return nil
	}
	var out []string
	for _, row := range qr.Rows {
		if len(row) > 0 {
			if s := strings.TrimSpace(queryCellString(row[0])); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func (e *Executor) routineDefinitionMap(ctx context.Context, cfg *conn.ConnConfig, schema string) map[string]string {
	out := map[string]string{}
	esc := strings.ReplaceAll(schema, "'", "''")
	switch cfg.Type {
	case conn.TypePostgres:
		if schema == "" {
			schema = "public"
			esc = schema
		}
		q := fmt.Sprintf(`SELECT p.proname || '(' || pg_get_function_identity_arguments(p.oid) || ')',
p.prokind::text, pg_get_functiondef(p.oid)
FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = '%s' AND p.prokind IN ('f','p')`, esc)
		if qr, err := e.Query(ctx, cfg, q, 0); err == nil && qr != nil {
			for _, row := range qr.Rows {
				if len(row) < 3 {
					continue
				}
				name := snapKey(queryCellString(row[0]))
				kind := "procedure"
				if strings.EqualFold(queryCellString(row[1]), "f") {
					kind = "function"
				}
				out[kind+":"+name] = queryCellString(row[2])
				// 同时允许按不带参数名匹配
				if idx := strings.Index(name, "("); idx > 0 {
					if _, exists := out[snapKey(name[:idx])]; !exists {
						out[snapKey(name[:idx])] = queryCellString(row[2])
					}
				}
			}
		}
	case conn.TypeMySQL:
		if procs, err := e.Procedures(ctx, cfg, schema); err == nil {
			for _, p := range procs {
				kind := strings.ToUpper(strings.TrimSpace(p.Type))
				if kind == "" {
					kind = "PROCEDURE"
				}
				q := fmt.Sprintf("SHOW CREATE %s `%s`", kind, strings.ReplaceAll(p.Name, "`", "``"))
				if qr, qerr := e.Query(ctx, cfg, q, 0); qerr == nil && qr != nil && len(qr.Rows) > 0 {
					row := qr.Rows[0]
					def := ""
					if len(row) >= 3 {
						def = queryCellString(row[2])
					} else if len(row) >= 2 {
						def = queryCellString(row[1])
					}
					k := strings.ToLower(kind) + ":" + snapKey(p.Name)
					out[k] = def
				}
			}
		}
	case conn.TypeDM:
		q := fmt.Sprintf(`SELECT OBJECT_NAME, OBJECT_TYPE, DBMS_METADATA.GET_DDL(OBJECT_TYPE, OBJECT_NAME, OWNER)
FROM ALL_OBJECTS WHERE OWNER = '%s' AND OBJECT_TYPE IN ('FUNCTION','PROCEDURE')`, esc)
		if qr, err := e.Query(ctx, cfg, q, 0); err == nil && qr != nil {
			for _, row := range qr.Rows {
				if len(row) < 3 {
					continue
				}
				k := strings.ToLower(queryCellString(row[1])) + ":" + snapKey(queryCellString(row[0]))
				out[k] = queryCellString(row[2])
			}
		}
	}
	return out
}

func (e *Executor) triggerDefinition(ctx context.Context, cfg *conn.ConnConfig, schema, table, trigger string) string {
	switch cfg.Type {
	case conn.TypeMySQL:
		q := fmt.Sprintf("SHOW CREATE TRIGGER `%s`", strings.ReplaceAll(trigger, "`", "``"))
		if qr, err := e.Query(ctx, cfg, q, 0); err == nil && qr != nil && len(qr.Rows) > 0 {
			row := qr.Rows[0]
			if len(row) >= 3 {
				return queryCellString(row[2])
			}
			if len(row) >= 2 {
				return queryCellString(row[1])
			}
		}
	case conn.TypePostgres:
		sc := schema
		if sc == "" {
			sc = "public"
		}
		q := fmt.Sprintf(`SELECT pg_get_triggerdef(t.oid) FROM pg_trigger t
JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE t.tgname = '%s' AND c.relname = '%s' AND n.nspname = '%s' AND NOT t.tgisinternal LIMIT 1`,
			strings.ReplaceAll(trigger, "'", "''"), strings.ReplaceAll(table, "'", "''"), strings.ReplaceAll(sc, "'", "''"))
		if qr, err := e.Query(ctx, cfg, q, 0); err == nil && qr != nil && len(qr.Rows) > 0 && len(qr.Rows[0]) > 0 {
			return queryCellString(qr.Rows[0][0])
		}
	case conn.TypeDM:
		q := fmt.Sprintf(`SELECT DBMS_METADATA.GET_DDL('TRIGGER', '%s', '%s') FROM DUAL`,
			strings.ReplaceAll(trigger, "'", "''"), strings.ReplaceAll(schema, "'", "''"))
		if qr, err := e.Query(ctx, cfg, q, 0); err == nil && qr != nil && len(qr.Rows) > 0 && len(qr.Rows[0]) > 0 {
			return queryCellString(qr.Rows[0][0])
		}
	}
	return ""
}

// ---- 跨方言类型映射 ----

func normalizeTypeBase(raw string) (base string, length, scale int, hasLen, hasScale bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	// 去掉 ClickHouse 包装
	for {
		trimmed := strings.TrimSpace(s)
		if strings.HasPrefix(trimmed, "nullable(") || strings.HasPrefix(trimmed, "lowcardinality(") {
			trimmed = trimmed[strings.IndexByte(trimmed, '(')+1:]
			trimmed = strings.TrimSuffix(strings.TrimSpace(trimmed), ")")
			s = trimmed
			continue
		}
		break
	}
	if i := strings.IndexByte(s, '('); i >= 0 {
		inside := strings.TrimSuffix(s[i+1:], ")")
		s = strings.TrimSpace(s[:i])
		parts := strings.Split(inside, ",")
		if len(parts) > 0 {
			fmt.Sscanf(strings.TrimSpace(parts[0]), "%d", &length)
			hasLen = length > 0
		}
		if len(parts) > 1 {
			fmt.Sscanf(strings.TrimSpace(parts[1]), "%d", &scale)
			hasScale = scale > 0
		}
	}
	return strings.TrimSpace(s), length, scale, hasLen, hasScale
}

// convertColumnTypeForTarget 把列类型映射到目标方言；返回目标方言的 Type/Length/Scale。
func convertColumnTypeForTarget(src conn.ConnType, dst conn.ConnType, col ColumnChange) (string, int, int, error) {
	if src == dst {
		return col.Type, col.Length, col.Scale, nil
	}
	raw := col.RawType
	if strings.TrimSpace(raw) == "" {
		raw = col.Type
	}
	base, length, scale, _, _ := normalizeTypeBase(raw)
	if length == 0 && col.Length > 0 {
		length = col.Length
	}
	if scale == 0 && col.Scale > 0 {
		scale = col.Scale
	}
	// 归一化常见别名
	switch base {
	case "character varying", "varchar2", "nvarchar", "nvarchar2", "character":
		if base == "character" {
			base = "char"
		} else {
			base = "varchar"
		}
	case "int4", "int8":
		// handled below via contains int
	case "int":
		base = "integer"
	case "bool":
		base = "boolean"
	case "clob":
		base = "text"
	case "number":
		if scale > 0 || col.Scale > 0 {
			base = "decimal"
		} else {
			base = "bigint"
		}
	case "bytea", "blob", "longblob", "binary", "varbinary":
		base = "binary"
	case "jsonb":
		base = "json"
	case "timestamp without time zone", "timestamp with time zone", "datetime2", "datetime":
		base = "datetime"
	case "date":
	case "time":
	}
	var out string
	switch dst {
	case conn.TypePostgres:
		switch {
		case base == "varchar":
			out = "varchar"
		case base == "char":
			out = "char"
		case containsAny(base, "text"):
			out = "text"
		case base == "smallint" || base == "int2" || base == "tinyint":
			out = "smallint"
		case base == "bigint" || base == "int8" || base == "int64" || base == "uint64":
			out = "bigint"
		case base == "integer" || base == "int" || base == "int4" || base == "int32" || base == "uint32" || base == "uint8" || base == "int16" || base == "uint16":
			out = "integer"
		case containsAny(base, "decimal", "numeric"):
			out = "numeric"
		case containsAny(base, "double", "float") || base == "real" || base == "float64" || base == "float32":
			out = "double precision"
		case base == "boolean":
			out = "boolean"
		case base == "datetime" || containsAny(base, "timestamp"):
			out = "timestamp"
		case base == "time":
			out = "time"
		case base == "uuid":
			out = "uuid"
		case base == "json":
			out = "jsonb"
		case base == "binary":
			out = "bytea"
		default:
			return "", 0, 0, fmt.Errorf("无法把源类型 %s 映射到 PostgreSQL", col.Type)
		}
	case conn.TypeMySQL:
		switch {
		case base == "varchar":
			out = "varchar"
		case base == "char":
			out = "char"
		case containsAny(base, "text"):
			out = "text"
		case base == "smallint" || base == "int2" || base == "tinyint":
			out = "smallint"
		case base == "bigint" || base == "int8" || base == "int64" || base == "uint64":
			out = "bigint"
		case base == "integer" || base == "int" || base == "int4" || base == "int32" || base == "uint32" || base == "uint8" || base == "int16" || base == "uint16":
			out = "int"
		case containsAny(base, "decimal", "numeric"):
			out = "decimal"
		case containsAny(base, "double", "float") || base == "real" || base == "float64" || base == "float32":
			out = "double"
		case base == "boolean":
			out = "tinyint"
			length = 1
		case base == "datetime" || containsAny(base, "timestamp"):
			out = "datetime"
		case base == "time":
			out = "time"
		case base == "uuid":
			out = "char"
			length = 36
		case base == "json":
			out = "json"
		case base == "binary":
			out = "longblob"
		default:
			return "", 0, 0, fmt.Errorf("无法把源类型 %s 映射到 MySQL", col.Type)
		}
	case conn.TypeDM:
		switch {
		case base == "varchar":
			out = "VARCHAR"
		case base == "char":
			out = "CHAR"
		case containsAny(base, "text"):
			out = "CLOB"
		case base == "smallint" || base == "int2" || base == "tinyint":
			out = "SMALLINT"
		case base == "bigint" || base == "int8" || base == "int64" || base == "uint64":
			out = "BIGINT"
		case base == "integer" || base == "int" || base == "int4" || base == "int32" || base == "uint32" || base == "uint8" || base == "int16" || base == "uint16":
			out = "INT"
		case containsAny(base, "decimal", "numeric"):
			out = "DECIMAL"
		case containsAny(base, "double", "float") || base == "real" || base == "float64" || base == "float32":
			out = "DOUBLE"
		case base == "boolean":
			out = "BIT"
		case base == "datetime" || containsAny(base, "timestamp"):
			out = "TIMESTAMP"
		case base == "time":
			out = "TIME"
		case base == "uuid":
			out = "CHAR"
			length = 36
		case base == "json":
			out = "CLOB"
		case base == "binary":
			out = "BLOB"
		default:
			return "", 0, 0, fmt.Errorf("无法把源类型 %s 映射到达梦", col.Type)
		}
	case conn.TypeClickHouse:
		switch {
		case base == "varchar" || base == "char" || containsAny(base, "text") || base == "uuid" || base == "json" || base == "binary":
			out = "String"
			length = 0
		case base == "smallint" || base == "int2" || base == "tinyint" || base == "int16":
			out = "Int16"
			length = 0
		case base == "bigint" || base == "int8" || base == "int64":
			out = "Int64"
			length = 0
		case base == "uint64":
			out = "UInt64"
			length = 0
		case base == "integer" || base == "int" || base == "int4" || base == "int32":
			out = "Int32"
			length = 0
		case base == "uint32" || base == "uint8" || base == "uint16":
			out = "UInt32"
			length = 0
		case containsAny(base, "decimal", "numeric"):
			out = "Decimal"
			if length == 0 {
				length = 18
			}
			if scale == 0 {
				scale = 4
			}
		case containsAny(base, "double", "float") || base == "real" || base == "float64":
			out = "Float64"
			length = 0
		case base == "float32":
			out = "Float32"
			length = 0
		case base == "boolean":
			out = "UInt8"
			length = 0
		case base == "date":
			out = "Date"
			length = 0
		case base == "datetime" || containsAny(base, "timestamp"):
			out = "DateTime"
			length = 0
		case base == "time":
			out = "String"
			length = 0
		default:
			return "", 0, 0, fmt.Errorf("无法把源类型 %s 映射到 ClickHouse", col.Type)
		}
	default:
		return "", 0, 0, fmt.Errorf("未知目标方言 %s", dst)
	}
	if dst == conn.TypePostgres || dst == conn.TypeMySQL || dst == conn.TypeDM {
		if out == "varchar" || out == "char" || out == "VARCHAR" || out == "CHAR" {
			if length == 0 {
				length = 255
			}
		} else if out == "decimal" || out == "numeric" || out == "DECIMAL" {
			if length == 0 {
				length = 18
			}
			if scale == 0 {
				scale = 4
			}
		} else if strings.EqualFold(out, "double") || strings.EqualFold(out, "double precision") {
			length, scale = 0, 0
		} else if out != "varchar" && out != "char" && out != "VARCHAR" && out != "CHAR" {
			length, scale = 0, 0
		}
	}
	return out, length, scale, nil
}

// normalizeDefinitionForCompare 抹平跨方言快照中的方言私有属性（字符集/排序规则/索引方法/内建类型长度），
// 避免 PG 的 text 与 MySQL 的 text(65535) 这类语义等价差异反复产生变更。
func normalizeDefinitionForCompare(def *TableDefinition) *TableDefinition {
	if def == nil {
		return nil
	}
	b, _ := json.Marshal(def)
	var cp TableDefinition
	_ = json.Unmarshal(b, &cp)
	cp.Charset, cp.Collation, cp.Engine, cp.RowFormat = "", "", "", ""
	for i := range cp.Columns {
		c := &cp.Columns[i]
		c.Charset, c.Collation = "", ""
		t := strings.ToLower(c.Type)
		if t != "varchar" && t != "char" && t != "nvarchar" && t != "nchar" && t != "decimal" && t != "numeric" {
			c.Length = 0
		}
		if t != "decimal" && t != "numeric" {
			c.Scale = 0
		}
	}
	for i := range cp.Indexes {
		cp.Indexes[i].Method = ""
	}
	return &cp
}

func convertDefinitionForTarget(src *TableDefinition, dst conn.ConnType) (*TableDefinition, []string, error) {
	if src == nil {
		return nil, nil, errors.New("源表结构为空")
	}
	b, _ := json.Marshal(src)
	var cp TableDefinition
	_ = json.Unmarshal(b, &cp)
	cp.DBType = string(dst)
	var warnings []string
	if src.DBType == string(dst) || src.DBType == "" {
		return &cp, warnings, nil
	}
	for i := range cp.Columns {
		c := &cp.Columns[i]
		t, l, s, err := convertColumnTypeForTarget(conn.ConnType(src.DBType), dst, *c)
		if err != nil {
			return nil, warnings, err
		}
		c.Type, c.Length, c.Scale = t, l, s
		c.RawType = ""
		// 清理方言相关的默认值表达式
		if c.Default != nil {
			dv := strings.TrimSpace(*c.Default)
			low := strings.ToLower(dv)
			if strings.Contains(low, "nextval") || strings.Contains(low, "::") || strings.Contains(low, "default_generated") ||
				strings.Contains(low, "current_timestamp") || strings.Contains(low, "now()") || strings.Contains(low, "sysdate") {
				c.Default = nil
				warnings = append(warnings, fmt.Sprintf("列 %s 的默认值 %q 为源方言表达式，跨方言部署时已省略", c.Name, dv))
			}
		}
		if dst == conn.TypeClickHouse {
			c.Charset, c.Collation = "", ""
		}
	}
	if dst == conn.TypeClickHouse {
		cp.Engine = ""
		cp.Charset, cp.Collation, cp.RowFormat = "", "", ""
	}
	return &cp, warnings, nil
}

// ---- DDL 辅助 ----

// splitGeneratedDDL 把结构化定义生成的 DDL 文本（可能含多条语句）拆成独立语句。
func splitGeneratedDDL(ddl string) []string {
	var out []string
	var b strings.Builder
	var quote byte
	for i := 0; i < len(ddl); i++ {
		ch := ddl[i]
		if quote != 0 {
			b.WriteByte(ch)
			if ch == quote {
				if i+1 < len(ddl) && ddl[i+1] == quote {
					b.WriteByte(ddl[i+1])
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			quote = ch
			b.WriteByte(ch)
			continue
		}
		if ch == ';' {
			if s := strings.TrimSpace(b.String()); s != "" {
				out = append(out, s)
			}
			b.Reset()
			continue
		}
		b.WriteByte(ch)
	}
	if s := strings.TrimSpace(b.String()); s != "" {
		out = append(out, s)
	}
	return out
}

func (e *Executor) createViewDDL(typ conn.ConnType, schema, name, def string) string {
	trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(def), ";"))
	up := strings.ToUpper(trimmed)
	if strings.HasPrefix(up, "CREATE ") {
		return trimmed
	}
	if trimmed == "" {
		return ""
	}
	ref := qualified(typ, schema, name)
	return fmt.Sprintf("CREATE OR REPLACE VIEW %s AS %s", ref, trimmed)
}

func dropObjectSQL(typ conn.ConnType, schema, name, kind string) string {
	ref := qualified(typ, schema, name)
	switch kind {
	case "table":
		return "DROP TABLE IF EXISTS " + ref
	case "view":
		return "DROP VIEW IF EXISTS " + ref
	case "sequence":
		return "DROP SEQUENCE IF EXISTS " + ref
	case "procedure":
		return "DROP PROCEDURE IF EXISTS " + ref
	case "function":
		return "DROP FUNCTION IF EXISTS " + ref
	case "trigger":
		return "DROP TRIGGER IF EXISTS " + ref
	}
	return ""
}

func (e *Executor) compareObjects(ctx context.Context, srcCfg, dstCfg *conn.ConnConfig, srcSchema, dstSchema string, opts SchemaCompareOptions) (*SchemaCompareResult, error) {
	srcSnap, err := e.collectSchemaSnapshot(ctx, srcCfg, srcSchema)
	if err != nil {
		return nil, fmt.Errorf("读取源结构失败: %w", err)
	}
	dstSnap, err := e.collectSchemaSnapshot(ctx, dstCfg, dstSchema)
	if err != nil {
		return nil, fmt.Errorf("读取目标结构失败: %w", err)
	}
	res := &SchemaCompareResult{
		Objects:  []SchemaObjectDiff{},
		Warnings: []string{},
	}
	res.Warnings = append(res.Warnings, srcSnap.Warnings...)
	res.Warnings = append(res.Warnings, dstSnap.Warnings...)
	srcType, dstType := srcCfg.Type, dstCfg.Type
	if srcType != dstType {
		res.Warnings = append(res.Warnings, fmt.Sprintf("跨方言对比：%s → %s，类型将按语义映射，默认值/引擎选项可能省略", srcType, dstType))
	}
	tableFilter := snapKey(opts.Table)

	tableSet := map[string]bool{}
	for k := range srcSnap.Tables {
		tableSet[k] = true
	}
	for k := range dstSnap.Tables {
		tableSet[k] = true
	}
	var tableKeys []string
	for k := range tableSet {
		if tableFilter != "" && k != tableFilter {
			continue
		}
		tableKeys = append(tableKeys, k)
	}
	sort.Strings(tableKeys)

	viewNamesCache := map[conn.ConnType]map[string]string{}
	for _, k := range tableKeys {
		srcDef := srcSnap.Tables[k]
		dstDef := dstSnap.Tables[k]
		name := k
		if srcDef != nil {
			name = srcDef.Table
		} else if dstDef != nil {
			name = dstDef.Table
		}
		obj := SchemaObjectDiff{
			Key: "table:" + k, Kind: "table", Name: name, Action: "", Details: []string{},
			DeploySQL: []string{}, RollbackSQL: []string{}, Dependencies: []string{}, Impacts: []string{},
			Compatible: true,
		}
		if srcDef != nil {
			obj.SourceName = srcDef.Table
			obj.SourceDDL = ddlOrError(srcType, srcDef)
		}
		if dstDef != nil {
			obj.TargetName = dstDef.Table
			obj.TargetDDL = ddlOrError(dstType, dstDef)
		}
		// 依赖与影响
		if srcDef != nil {
			for _, fk := range srcDef.ForeignKeys {
				dep := fk.RefTable
				if dep != "" {
					obj.Dependencies = append(obj.Dependencies, "外键引用表 "+dep)
				}
			}
			obj.Impacts = append(obj.Impacts,
				fmt.Sprintf("字段 %d 个", len(srcDef.Columns)),
				fmt.Sprintf("索引 %d 个", len(srcDef.Indexes)),
				fmt.Sprintf("外键 %d 个", len(srcDef.ForeignKeys)),
			)
			// 视图依赖（在源库视图定义里找表名）
			if viewNamesCache[srcType] == nil {
				viewNamesCache[srcType] = map[string]string{}
			}
			for vn, vd := range srcSnap.Views {
				if strings.Contains(strings.ToLower(vd), k) {
					obj.Dependencies = append(obj.Dependencies, "视图 "+vn+" 引用本表")
				}
			}
		}
		switch {
		case srcDef != nil && dstDef == nil:
			obj.Action = "add"
			conv, warns, cerr := convertDefinitionForTarget(srcDef, dstType)
			res.Warnings = append(res.Warnings, warns...)
			if cerr != nil {
				obj.Compatible = false
				obj.IncompatibleReason = cerr.Error()
				obj.Details = append(obj.Details, obj.IncompatibleReason)
				obj.DeploySQL = nil
			} else {
				conv.Schema = dstSchema
				createSQL, derr := DefinitionToDDL(dstType, conv)
				if derr != nil {
					obj.Compatible = false
					obj.IncompatibleReason = "生成建表 SQL 失败: " + derr.Error()
				} else {
					obj.DeploySQL = splitGeneratedDDL(createSQL)
				}
				obj.RollbackSQL = []string{dropObjectSQL(dstType, dstSchema, dstNameForTable(dstDef, srcDef.Table), "table")}
			}
			obj.Detail = fmt.Sprintf("目标缺少表 %s，将新建（%d 个字段）", name, len(srcDef.Columns))
			obj.Details = append(obj.Details, obj.Detail)
		case srcDef == nil && dstDef != nil:
			obj.Action = "drop"
			dstName := dstDef.Table
			obj.SourceName = ""
			obj.TargetName = dstName
			obj.DeploySQL = []string{dropObjectSQL(dstType, dstSchema, dstName, "table")}
			createTarget, derr := DefinitionToDDL(dstType, dstDef)
			if derr == nil {
				obj.RollbackSQL = splitGeneratedDDL(createTarget)
				obj.Impacts = append(obj.Impacts, "回滚需重建表结构，已删除的数据无法通过结构回滚恢复")
			}
			obj.Detail = fmt.Sprintf("目标多出表 %s，将被删除（数据不可恢复）", name)
			obj.Details = append(obj.Details, obj.Detail)
		case srcDef != nil && dstDef != nil:
			conv, warns, cerr := convertDefinitionForTarget(srcDef, dstType)
			res.Warnings = append(res.Warnings, warns...)
			if cerr != nil {
				obj.Action = "modify"
				obj.Compatible = false
				obj.IncompatibleReason = cerr.Error()
				obj.Details = append(obj.Details, obj.IncompatibleReason)
				obj.Detail = "结构存在差异，但类型无法映射到目标方言"
				break
			}
			cmpSrc, cmpDst := conv, dstDef
			if srcType != dstType {
				cmpSrc = normalizeDefinitionForCompare(conv)
				cmpDst = normalizeDefinitionForCompare(dstDef)
			}
			diff := DiffDefinitions(cmpSrc, cmpDst, opts.DropExtra)
			if len(diff.Items) == 0 {
				continue
			}
			obj.Action = "modify"
			for _, item := range diff.Items {
				obj.Details = append(obj.Details, fmt.Sprintf("%s %s: %s", item.Kind, item.Action, item.Detail))
			}
			obj.Detail = fmt.Sprintf("表结构存在 %d 项差异", len(diff.Items))
			// 重命名候选：新增字段与删除字段类型签名相同
			var addedCols, droppedCols []ColumnChange
			for _, c := range diff.Alter.Columns {
				if c.Action == ActionAdd {
					addedCols = append(addedCols, c)
				} else if c.Action == ActionDrop {
					droppedCols = append(droppedCols, c)
				}
			}
			for _, ac := range addedCols {
				for _, dc := range droppedCols {
					if strings.EqualFold(ac.Type, dc.Type) && ac.Length == dc.Length && ac.Scale == dc.Scale && ac.Nullable == dc.Nullable {
						obj.RenameCandidates = append(obj.RenameCandidates, fmt.Sprintf("%s → %s（类型一致，可能是重命名）", dc.Name, ac.Name))
					}
				}
			}
			stmts, berr := BuildAlterStatements(dstType, diff.Alter)
			if berr != nil {
				obj.Compatible = false
				obj.IncompatibleReason = "生成变更 SQL 失败: " + berr.Error()
			} else {
				obj.DeploySQL = stmts
			}
			// 回滚：把当前（源等价结构）恢复为目标原始结构
			rev := DiffDefinitions(cmpDst, cmpSrc, true)
			if rstmt, rerr := BuildAlterStatements(dstType, rev.Alter); rerr == nil {
				obj.RollbackSQL = rstmt
			}
		}
		if !obj.Compatible {
			res.Summary.Incompatible++
		}
		res.Summary.RenameCandidates += len(obj.RenameCandidates)
		switch obj.Action {
		case "add":
			res.Summary.Added++
		case "drop":
			res.Summary.Dropped++
		case "modify":
			res.Summary.Modified++
		}
		res.Objects = append(res.Objects, obj)
	}

	if tableFilter == "" {
		// 视图
		viewSet := map[string]bool{}
		for k := range srcSnap.Views {
			viewSet[k] = true
		}
		for k := range dstSnap.Views {
			viewSet[k] = true
		}
		var vkeys []string
		for k := range viewSet {
			vkeys = append(vkeys, k)
		}
		sort.Strings(vkeys)
		for _, k := range vkeys {
			sdef, sok := srcSnap.Views[k]
			ddef, dok := dstSnap.Views[k]
			obj := SchemaObjectDiff{
				Key: "view:" + k, Kind: "view", Name: k, Details: []string{},
				DeploySQL: []string{}, RollbackSQL: []string{}, Dependencies: []string{}, Impacts: []string{}, Compatible: true,
			}
			if sok {
				obj.SourceDDL = sdef
				obj.SourceName = k
			}
			if dok {
				obj.TargetDDL = ddef
				obj.TargetName = k
			}
			norm := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
			switch {
			case sok && !dok:
				obj.Action = "add"
				obj.Detail = "目标缺少视图 " + k
				obj.Details = append(obj.Details, obj.Detail)
				if create := e.createViewDDL(dstType, dstSchema, k, sdef); create != "" {
					obj.DeploySQL = []string{create}
				} else if sdef == "" {
					obj.Compatible = false
					obj.IncompatibleReason = "无法读取源视图定义"
				}
				obj.RollbackSQL = []string{dropObjectSQL(dstType, dstSchema, k, "view")}
			case !sok && dok:
				obj.Action = "drop"
				obj.Detail = "目标多出视图 " + k
				obj.Details = append(obj.Details, obj.Detail)
				obj.DeploySQL = []string{dropObjectSQL(dstType, dstSchema, k, "view")}
				if create := e.createViewDDL(dstType, dstSchema, k, ddef); create != "" {
					obj.RollbackSQL = []string{create}
				}
			case sok && dok && norm(sdef) != norm(ddef):
				obj.Action = "modify"
				obj.Detail = "视图定义不同"
				obj.Details = append(obj.Details, obj.Detail)
				if create := e.createViewDDL(dstType, dstSchema, k, sdef); create != "" {
					obj.DeploySQL = []string{create}
				} else {
					obj.Compatible = false
					obj.IncompatibleReason = "无法读取源或目标视图定义"
				}
				if create := e.createViewDDL(dstType, dstSchema, k, ddef); create != "" {
					obj.RollbackSQL = []string{create}
				}
			default:
				continue
			}
			res.Summary.Total++
			res.Objects = append(res.Objects, obj)
			addSummaryByAction(&res.Summary, obj.Action, &res.Summary.Incompatible, !obj.Compatible)
		}

		// 函数 / 存储过程
		rset := map[string]bool{}
		for k := range srcSnap.Routines {
			rset[k] = true
		}
		for k := range dstSnap.Routines {
			rset[k] = true
		}
		var rkeys []string
		for k := range rset {
			rkeys = append(rkeys, k)
		}
		sort.Strings(rkeys)
		for _, k := range rkeys {
			parts := strings.SplitN(k, ":", 2)
			kind, name := "procedure", k
			if len(parts) == 2 {
				kind, name = parts[0], parts[1]
			}
			sdef, sok := srcSnap.Routines[k]
			ddef, dok := dstSnap.Routines[k]
			obj := SchemaObjectDiff{
				Key: "routine:" + k, Kind: "routine", Name: name, Details: []string{},
				DeploySQL: []string{}, RollbackSQL: []string{}, Dependencies: []string{}, Impacts: []string{}, Compatible: true,
			}
			if sok {
				obj.SourceDDL = sdef
				obj.SourceName = name
			}
			if dok {
				obj.TargetDDL = ddef
				obj.TargetName = name
			}
			norm := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
			dropSQL := dropObjectSQL(dstType, dstSchema, name, kind)
			switch {
			case sok && !dok:
				obj.Action = "add"
				obj.Detail = fmt.Sprintf("目标缺少%s %s", routineKindLabel(kind), name)
				obj.Details = append(obj.Details, obj.Detail)
				if strings.TrimSpace(sdef) != "" {
					obj.DeploySQL = []string{strings.TrimRight(strings.TrimSpace(sdef), ";")}
				} else {
					obj.Compatible = false
					obj.IncompatibleReason = "当前方言无法读取源函数/存储过程定义，需手工迁移"
				}
				obj.RollbackSQL = []string{dropSQL}
			case !sok && dok:
				obj.Action = "drop"
				obj.Detail = fmt.Sprintf("目标多出%s %s", routineKindLabel(kind), name)
				obj.Details = append(obj.Details, obj.Detail)
				obj.DeploySQL = []string{dropSQL}
				if strings.TrimSpace(ddef) != "" {
					obj.RollbackSQL = []string{strings.TrimRight(strings.TrimSpace(ddef), ";")}
				}
			case sok && dok && norm(sdef) != norm(ddef):
				obj.Action = "modify"
				obj.Detail = fmt.Sprintf("%s %s 定义不同", routineKindLabel(kind), name)
				obj.Details = append(obj.Details, obj.Detail)
				if strings.TrimSpace(sdef) != "" {
					obj.DeploySQL = []string{dropSQL, strings.TrimRight(strings.TrimSpace(sdef), ";")}
				} else {
					obj.Compatible = false
					obj.IncompatibleReason = "当前方言无法读取定义，需手工迁移"
				}
				if strings.TrimSpace(ddef) != "" {
					obj.RollbackSQL = []string{dropSQL, strings.TrimRight(strings.TrimSpace(ddef), ";")}
				}
			default:
				continue
			}
			res.Summary.Total++
			res.Objects = append(res.Objects, obj)
			addSummaryByAction(&res.Summary, obj.Action, &res.Summary.Incompatible, !obj.Compatible)
		}

		// 触发器
		tset := map[string]bool{}
		for k := range srcSnap.Triggers {
			tset[k] = true
		}
		for k := range dstSnap.Triggers {
			tset[k] = true
		}
		var tkeys []string
		for k := range tset {
			tkeys = append(tkeys, k)
		}
		sort.Strings(tkeys)
		for _, k := range tkeys {
			sdef, sok := srcSnap.Triggers[k]
			ddef, dok := dstSnap.Triggers[k]
			obj := SchemaObjectDiff{
				Key: "trigger:" + k, Kind: "trigger", Name: k, Details: []string{},
				DeploySQL: []string{}, RollbackSQL: []string{}, Dependencies: []string{}, Impacts: []string{}, Compatible: true,
			}
			if sok {
				obj.SourceDDL = sdef
				obj.SourceName = k
			}
			if dok {
				obj.TargetDDL = ddef
				obj.TargetName = k
			}
			dropSQL := dropObjectSQL(dstType, dstSchema, k, "trigger")
			norm := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
			switch {
			case sok && !dok:
				obj.Action = "add"
				obj.Detail = "目标缺少触发器 " + k
				obj.Details = append(obj.Details, obj.Detail)
				if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sdef)), "CREATE ") {
					obj.DeploySQL = []string{strings.TrimRight(strings.TrimSpace(sdef), ";")}
				} else {
					obj.Compatible = false
					obj.IncompatibleReason = "当前方言无法读取触发器定义，需手工迁移"
				}
				obj.RollbackSQL = []string{dropSQL}
			case !sok && dok:
				obj.Action = "drop"
				obj.Detail = "目标多出触发器 " + k
				obj.Details = append(obj.Details, obj.Detail)
				obj.DeploySQL = []string{dropSQL}
				if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddef)), "CREATE ") {
					obj.RollbackSQL = []string{strings.TrimRight(strings.TrimSpace(ddef), ";")}
				}
			case sok && dok && norm(sdef) != norm(ddef):
				obj.Action = "modify"
				obj.Detail = "触发器定义不同: " + k
				obj.Details = append(obj.Details, obj.Detail)
				if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sdef)), "CREATE ") {
					obj.DeploySQL = []string{dropSQL, strings.TrimRight(strings.TrimSpace(sdef), ";")}
				} else {
					obj.Compatible = false
					obj.IncompatibleReason = "当前方言无法读取触发器定义，需手工迁移"
				}
				if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddef)), "CREATE ") {
					obj.RollbackSQL = []string{dropSQL, strings.TrimRight(strings.TrimSpace(ddef), ";")}
				}
			default:
				continue
			}
			res.Summary.Total++
			res.Objects = append(res.Objects, obj)
			addSummaryByAction(&res.Summary, obj.Action, &res.Summary.Incompatible, !obj.Compatible)
		}

		// 序列
		sseq := map[string]bool{}
		for k := range srcSnap.Sequences {
			sseq[k] = true
		}
		for k := range dstSnap.Sequences {
			sseq[k] = true
		}
		var skeys []string
		for k := range sseq {
			skeys = append(skeys, k)
		}
		sort.Strings(skeys)
		for _, k := range skeys {
			_, sok := srcSnap.Sequences[k]
			_, dok := dstSnap.Sequences[k]
			obj := SchemaObjectDiff{
				Key: "sequence:" + k, Kind: "sequence", Name: k, Details: []string{},
				DeploySQL: []string{}, RollbackSQL: []string{}, Dependencies: []string{}, Impacts: []string{}, Compatible: true,
			}
			ref := qualified(dstType, dstSchema, k)
			switch {
			case sok && !dok:
				obj.Action = "add"
				obj.Detail = "目标缺少序列 " + k
				obj.Details = append(obj.Details, obj.Detail)
				obj.DeploySQL = []string{"CREATE SEQUENCE " + ref}
				obj.RollbackSQL = []string{dropObjectSQL(dstType, dstSchema, k, "sequence")}
			case !sok && dok:
				obj.Action = "drop"
				obj.Detail = "目标多出序列 " + k
				obj.Details = append(obj.Details, obj.Detail)
				obj.DeploySQL = []string{dropObjectSQL(dstType, dstSchema, k, "sequence")}
				obj.RollbackSQL = []string{"CREATE SEQUENCE " + ref}
			default:
				continue
			}
			res.Summary.Total++
			res.Objects = append(res.Objects, obj)
			addSummaryByAction(&res.Summary, obj.Action, &res.Summary.Incompatible, !obj.Compatible)
		}
	}

	// 部署审阅
	rev := SchemaDeploymentReview{
		TargetConnID: dstCfg.ID, TargetConnName: dstCfg.Name, TargetDatabase: dstCfg.Database, TargetSchema: dstSchema,
		Warnings: []string{}, Statements: []string{}, Rollback: []string{}, Transactional: false,
	}
	// TargetConnID 会被 API 层覆盖为外部传入的 target.connId；这里先用 cfg.Name 占位
	if rev.TargetConnName == "" {
		rev.TargetConnName = string(dstType)
	}
	for _, obj := range res.Objects {
		if !obj.Compatible {
			rev.Warnings = append(rev.Warnings, fmt.Sprintf("%s %s 不兼容：%s", obj.Kind, obj.Name, obj.IncompatibleReason))
		}
		for _, s := range obj.DeploySQL {
			if strings.TrimSpace(s) != "" {
				rev.Statements = append(rev.Statements, s)
			}
		}
		for _, s := range obj.RollbackSQL {
			if strings.TrimSpace(s) != "" {
				rev.Rollback = append(rev.Rollback, s)
			}
		}
		if obj.Action == "drop" {
			rev.HighRisk = true
			rev.Warnings = append(rev.Warnings, fmt.Sprintf("将删除目标对象 %s %s，数据不可恢复", obj.Kind, obj.Name))
		}
		if obj.Action == "modify" && len(obj.RenameCandidates) > 0 {
			rev.Warnings = append(rev.Warnings, fmt.Sprintf("%s 存在重命名候选：%s", obj.Name, strings.Join(obj.RenameCandidates, "；")))
		}
		if len(obj.RollbackSQL) == 0 && obj.Action != "" {
			rev.Warnings = append(rev.Warnings, fmt.Sprintf("%s %s 无可执行回滚语句，需提前备份", obj.Kind, obj.Name))
		}
	}
	if len(rev.Statements) > 0 {
		rev.Transactional = false
		rev.Warnings = append(rev.Warnings, "结构部署按语句顺序执行且中途失败不会自动回滚，请先在备份/测试环境验证")
	}
	rev.StatementCount = len(rev.Statements)
	res.Deployment = rev
	res.Summary.Total = res.Summary.Added + res.Summary.Modified + res.Summary.Dropped
	return res, nil
}

func routineKindLabel(kind string) string {
	if strings.EqualFold(kind, "function") {
		return "函数"
	}
	return "存储过程"
}

func addSummaryByAction(sum *SchemaCompareSummary, action string, incompatible *int, incomp bool) {
	if incomp {
		(*incompatible)++
	}
	switch action {
	case "add":
		sum.Added++
	case "drop":
		sum.Dropped++
	case "modify":
		sum.Modified++
	}
}

func ddlOrError(typ conn.ConnType, def *TableDefinition) string {
	if def == nil {
		return ""
	}
	if ddl, err := DefinitionToDDL(typ, def); err == nil {
		return ddl
	}
	return ""
}

func dstNameForTable(def *TableDefinition, fallback string) string {
	if def != nil && def.Table != "" {
		return def.Table
	}
	return fallback
}

// CompareSchemas 对两个连接/模式的全部对象（或指定表）做结构对比。
func (e *Executor) CompareSchemas(ctx context.Context, srcCfg, dstCfg *conn.ConnConfig, srcSchema, dstSchema string, opts SchemaCompareOptions) (*SchemaCompareResult, error) {
	return e.compareObjects(ctx, srcCfg, dstCfg, srcSchema, dstSchema, opts)
}

// ApplySchemaStatements 在目标连接上顺序执行部署 SQL（不自动回滚，首错停止）。
func (e *Executor) ApplySchemaStatements(ctx context.Context, cfg *conn.ConnConfig, statements []string) (int, []map[string]any, error) {
	applied := 0
	results := make([]map[string]any, 0, len(statements))
	for i, stmt := range statements {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if ctx.Err() != nil {
			return applied, results, ctx.Err()
		}
		res, err := e.Exec(ctx, cfg, stmt)
		item := map[string]any{"index": i, "sql": stmt}
		if err != nil {
			item["status"] = "failed"
			item["error"] = err.Error()
			results = append(results, item)
			return applied, results, fmt.Errorf("第 %d 条语句失败: %w", i+1, err)
		}
		applied++
		item["status"] = "applied"
		if res != nil {
			item["affected"] = res.Affected
			item["elapsedMs"] = res.ElapsedMs
		}
		results = append(results, item)
	}
	return applied, results, nil
}
