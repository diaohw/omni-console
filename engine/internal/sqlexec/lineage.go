package sqlexec

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// ColumnLineageNode 血缘图中的一个字段节点。
type ColumnLineageNode struct {
	ID         string `json:"id"`
	Schema     string `json:"schema"`
	Table      string `json:"table"`
	Column     string `json:"column"`
	DataType   string `json:"dataType"`
	PrimaryKey bool   `json:"primaryKey"`
	TableKind  string `json:"tableKind"` // table / view
}

// ColumnLineageEdge 两个字段之间的血缘关系及置信度。
type ColumnLineageEdge struct {
	ID         string  `json:"id"`
	From       string  `json:"from"`
	To         string  `json:"to"`
	Kind       string  `json:"kind"`       // fk / view / name
	Confidence string  `json:"confidence"` // high / medium / low
	Score      float64 `json:"score"`
	Evidence   string  `json:"evidence"`
}

type ColumnLineageSummary struct {
	Tables     int `json:"tables"`
	Views      int `json:"views"`
	Columns    int `json:"columns"`
	Edges      int `json:"edges"`
	ForeignKey int `json:"foreignKeyEdges"`
	ViewEdges  int `json:"viewEdges"`
	NameEdges  int `json:"nameEdges"`
}

// ColumnLineageResult 字段血缘分析结果（基于元数据，不扫描表数据）。
type ColumnLineageResult struct {
	Schema   string               `json:"schema"`
	Nodes    []ColumnLineageNode  `json:"nodes"`
	Edges    []ColumnLineageEdge  `json:"edges"`
	Summary  ColumnLineageSummary `json:"summary"`
	Warnings []string             `json:"warnings,omitempty"`
}

func lineageNodeID(tableKind, table, column string) string {
	return strings.ToLower(tableKind + ":" + table + "." + column)
}

func normalizeColKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// ColumnLineage 收集模式下的表/视图字段，并用外键、视图引用和同名字段生成置信度血缘。
//
// 置信度规则（纯元数据启发式）：
//   - 外键：0.95（high），证据为约束名；
//   - 视图引用：0.75（high），视图定义中出现基表名且输出字段同名；
//   - 同名字段：名称完全一致 0.55（medium），名称一致且类型族一致 0.65（medium）；
//     名称包含关系（如 user_id / id）0.35（low）。
func (e *Executor) ColumnLineage(ctx context.Context, cfg *conn.ConnConfig, schema string) (*ColumnLineageResult, error) {
	res := &ColumnLineageResult{Schema: schema, Nodes: []ColumnLineageNode{}, Edges: []ColumnLineageEdge{}}

	listArg := cfg.Database
	if cfg.Type == conn.TypeDM && schema != "" {
		listArg = schema
	}
	tables, err := e.Tables(ctx, cfg, listArg)
	if err != nil {
		return nil, err
	}
	var tableNames []string
	for _, t := range tables {
		if t.Type != "" && t.Type != "table" {
			continue
		}
		if cfg.Type == conn.TypePostgres && schema != "" && t.Schema != "" && !strings.EqualFold(t.Schema, schema) {
			continue
		}
		tableNames = append(tableNames, t.Name)
	}
	sort.Strings(tableNames)

	colsByTable := map[string][]dialect.ColumnMeta{}
	tableSet := map[string]string{}
	var allTables []struct {
		name string
		kind string
		cols []dialect.ColumnMeta
	}
	for _, name := range tableNames {
		cols, cerr := e.Columns(ctx, cfg, schema, name)
		if cerr != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("读取表 %s 字段失败: %v", name, cerr))
			continue
		}
		colsByTable[strings.ToLower(name)] = cols
		tableSet[strings.ToLower(name)] = name
		allTables = append(allTables, struct {
			name string
			kind string
			cols []dialect.ColumnMeta
		}{name, "table", cols})
		for _, c := range cols {
			res.Nodes = append(res.Nodes, ColumnLineageNode{
				ID: lineageNodeID("table", name, c.Name), Schema: schema, Table: name, Column: c.Name,
				DataType: columnDataTypeText(c), PrimaryKey: c.PrimaryKey, TableKind: "table",
			})
		}
	}
	res.Summary.Tables = len(allTables)

	// 外键关系
	for _, name := range tableNames {
		fks, ferr := e.ForeignKeys(ctx, cfg, schema, name)
		if ferr != nil {
			continue
		}
		for _, fk := range fks {
			refTable := fk.RefTable
			refTableKey := strings.ToLower(refTable)
			// 某些方言 RefTable 可能带 schema 前缀
			if idx := strings.LastIndex(refTable, "."); idx >= 0 {
				refTable = strings.Trim(refTable[idx+1:], `"`+"`")
				refTableKey = strings.ToLower(refTable)
			}
			refCol := fk.RefColumn
			if idx := strings.LastIndex(refCol, "."); idx >= 0 {
				refCol = strings.Trim(refCol[idx+1:], `"`+"`")
			}
			fromID := lineageNodeID("table", name, fk.Column)
			toID := lineageNodeID("table", refTable, refCol)
			if _, ok := colsByTable[strings.ToLower(name)]; !ok {
				continue
			}
			if _, ok := colsByTable[refTableKey]; !ok {
				continue
			}
			res.Edges = append(res.Edges, ColumnLineageEdge{
				ID:   fmt.Sprintf("fk:%s.%s->%s.%s", name, fk.Column, refTable, refCol),
				From: fromID, To: toID, Kind: "fk", Confidence: "high", Score: 0.95,
				Evidence: fmt.Sprintf("外键 %s 约束", fk.Name),
			})
			res.Summary.ForeignKey++
		}
	}

	// 视图及视图输出字段
	views, verr := e.Views(ctx, cfg, schema)
	if verr == nil && len(views) > 0 {
		defs := e.viewDefinitionMap(ctx, cfg, schema)
		for _, v := range views {
			if cfg.Type == conn.TypePostgres && schema != "" && v.Schema != "" && !strings.EqualFold(v.Schema, schema) {
				continue
			}
			vcols, cerr := e.Columns(ctx, cfg, schema, v.Name)
			if cerr != nil || len(vcols) == 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("读取视图 %s 字段失败，血缘跳过该视图", v.Name))
				continue
			}
			def := defs[strings.ToLower(v.Name)]
			for _, c := range vcols {
				res.Nodes = append(res.Nodes, ColumnLineageNode{
					ID: lineageNodeID("view", v.Name, c.Name), Schema: schema, Table: v.Name, Column: c.Name,
					DataType: columnDataTypeText(c), PrimaryKey: false, TableKind: "view",
				})
			}
			res.Summary.Views++
			if strings.TrimSpace(def) == "" {
				continue
			}
			lowerDef := strings.ToLower(def)
			// 视图定义中出现的基表（按表名整词匹配），同名字段建立视图血缘
			for _, tbl := range tableNames {
				if !containsWordLower(lowerDef, strings.ToLower(tbl)) {
					continue
				}
				for _, vc := range vcols {
					key := normalizeColKey(vc.Name)
					for _, bc := range colsByTable[strings.ToLower(tbl)] {
						if normalizeColKey(bc.Name) != key {
							continue
						}
						res.Edges = append(res.Edges, ColumnLineageEdge{
							ID:   fmt.Sprintf("view:%s.%s->%s.%s", tbl, bc.Name, v.Name, vc.Name),
							From: lineageNodeID("table", tbl, bc.Name), To: lineageNodeID("view", v.Name, vc.Name),
							Kind: "view", Confidence: "high", Score: 0.75,
							Evidence: fmt.Sprintf("视图 %s 引用表 %s", v.Name, tbl),
						})
						res.Summary.ViewEdges++
						break
					}
				}
			}
		}
	}
	if verr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("读取视图失败: %v", verr))
	}

	// 同名字段关系（排除已经存在外键/视图关系的同一对节点）
	existing := map[string]bool{}
	for _, ed := range res.Edges {
		existing[ed.From+"->"+ed.To] = true
		existing[ed.To+"->"+ed.From] = true
	}
	for i := 0; i < len(allTables); i++ {
		for j := i + 1; j < len(allTables); j++ {
			ta, tb := allTables[i], allTables[j]
			for _, ca := range ta.cols {
				for _, cb := range tb.cols {
					if normalizeColKey(ca.Name) != normalizeColKey(cb.Name) {
						continue
					}
					if isNoiseColumn(ca.Name) {
						continue
					}
					aID := lineageNodeID(ta.kind, ta.name, ca.Name)
					bID := lineageNodeID(tb.kind, tb.name, cb.Name)
					if existing[aID+"->"+bID] || existing[bID+"->"+aID] {
						continue
					}
					score := 0.55
					conf := "medium"
					evidence := fmt.Sprintf("同名字段 %s", ca.Name)
					if typeFamily(ca.DataType) != "" && typeFamily(ca.DataType) == typeFamily(cb.DataType) {
						score = 0.65
						evidence += "，类型族一致"
					}
					res.Edges = append(res.Edges, ColumnLineageEdge{
						ID:   fmt.Sprintf("name:%s.%s->%s.%s", ta.name, ca.Name, tb.name, cb.Name),
						From: aID, To: bID, Kind: "name", Confidence: conf, Score: score, Evidence: evidence,
					})
					res.Summary.NameEdges++
				}
			}
		}
	}

	// 名称包含关系（只在不同表的主键/外键候选间，降低噪声）：如 user_id -> users.id 已由外键覆盖，
	// 对命名后缀相同且含 _id 的字段给出低置信度提示。
	for i := 0; i < len(allTables); i++ {
		for j := 0; j < len(allTables); j++ {
			if i == j {
				continue
			}
			ta, tb := allTables[i], allTables[j]
			for _, ca := range ta.cols {
				if !strings.HasSuffix(strings.ToLower(ca.Name), "_id") {
					continue
				}
				prefix := strings.TrimSuffix(strings.ToLower(ca.Name), "_id")
				refTable := tb.name
				if strings.ToLower(refTable) != prefix && strings.ToLower(refTable) != prefix+"s" && strings.ToLower(refTable) != prefix+"es" {
					continue
				}
				if len(tb.cols) == 0 || !tb.cols[0].PrimaryKey {
					continue
				}
				pkCol := tb.cols[0]
				for _, pk := range tb.cols {
					if pk.PrimaryKey {
						pkCol = pk
						break
					}
				}
				if pkCol.Name == "" || !strings.EqualFold(pkCol.Name, "id") {
					continue
				}
				aID := lineageNodeID(ta.kind, ta.name, ca.Name)
				bID := lineageNodeID(tb.kind, tb.name, pkCol.Name)
				if existing[aID+"->"+bID] || existing[bID+"->"+aID] {
					continue
				}
				res.Edges = append(res.Edges, ColumnLineageEdge{
					ID:   fmt.Sprintf("name-low:%s.%s->%s.%s", ta.name, ca.Name, tb.name, pkCol.Name),
					From: aID, To: bID, Kind: "name", Confidence: "low", Score: 0.35,
					Evidence: fmt.Sprintf("%s 命名为 %s，引用表 %s 主键", ta.name+"."+ca.Name, ca.Name, tb.name),
				})
				res.Summary.NameEdges++
			}
		}
	}

	// 去重（按 From/To/Kind，保留置信度更高的一条）
	dedup := map[string]ColumnLineageEdge{}
	for _, ed := range res.Edges {
		key := ed.From + "|" + ed.To + "|" + ed.Kind
		if old, ok := dedup[key]; ok && old.Score >= ed.Score {
			continue
		}
		dedup[key] = ed
	}
	res.Edges = make([]ColumnLineageEdge, 0, len(dedup))
	for _, ed := range dedup {
		res.Edges = append(res.Edges, ed)
	}
	sort.Slice(res.Edges, func(i, j int) bool {
		if res.Edges[i].Score != res.Edges[j].Score {
			return res.Edges[i].Score > res.Edges[j].Score
		}
		return res.Edges[i].ID < res.Edges[j].ID
	})
	res.Summary.Columns = len(res.Nodes)
	res.Summary.Edges = len(res.Edges)
	return res, nil
}

func columnDataTypeText(c dialect.ColumnMeta) string {
	t := c.RawType
	if t == "" {
		t = c.DataType
	}
	if c.Length > 0 && !strings.Contains(t, "(") {
		if c.Scale > 0 {
			t = fmt.Sprintf("%s(%d,%d)", t, c.Length, c.Scale)
		} else {
			t = fmt.Sprintf("%s(%d)", t, c.Length)
		}
	}
	return t
}

func containsWordLower(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	for start := 0; ; {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		pos := start + idx
		before := pos == 0 || !isWordRune(rune(haystack[pos-1]))
		afterPos := pos + len(needle)
		after := afterPos >= len(haystack) || !isWordRune(rune(haystack[afterPos]))
		if before && after {
			return true
		}
		start = pos + len(needle)
	}
}

func isWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func typeFamily(t string) string {
	low := strings.ToLower(strings.TrimSpace(t))
	if i := strings.IndexByte(low, '('); i >= 0 {
		low = strings.TrimSpace(low[:i])
	}
	switch {
	case containsAny(low, "int", "serial", "number", "numeric", "decimal"):
		if containsAny(low, "char", "text") {
			return "string"
		}
		return "number"
	case containsAny(low, "char", "text", "clob", "string"):
		return "string"
	case containsAny(low, "date", "time"):
		return "time"
	case containsAny(low, "bool", "bit"):
		return "bool"
	case containsAny(low, "blob", "binary", "bytea"):
		return "binary"
	case containsAny(low, "json"):
		return "json"
	case containsAny(low, "uuid"):
		return "uuid"
	default:
		return ""
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func isNoiseColumn(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "id", "created_at", "updated_at", "create_time", "update_time", "deleted_at", "deleted", "version":
		return true
	}
	return false
}

// viewDefinitionMap 返回视图名（小写）到视图定义 SQL 的映射，按方言尽力查询，失败返回空。
func (e *Executor) viewDefinitionMap(ctx context.Context, cfg *conn.ConnConfig, schema string) map[string]string {
	out := map[string]string{}
	esc := strings.ReplaceAll(schema, "'", "''")
	var q string
	switch cfg.Type {
	case conn.TypePostgres:
		if schema == "" {
			schema = "public"
			esc = schema
		}
		q = fmt.Sprintf("SELECT table_name, view_definition FROM information_schema.views WHERE table_schema = '%s'", esc)
	case conn.TypeMySQL:
		dbName := schema
		if dbName == "" {
			dbName = cfg.Database
		}
		q = fmt.Sprintf("SELECT TABLE_NAME, VIEW_DEFINITION FROM information_schema.VIEWS WHERE TABLE_SCHEMA = '%s'", strings.ReplaceAll(dbName, "'", "''"))
	case conn.TypeDM:
		q = fmt.Sprintf("SELECT VIEW_NAME, TEXT FROM ALL_VIEWS WHERE OWNER = '%s'", esc)
	case conn.TypeClickHouse:
		dbName := schema
		if dbName == "" {
			dbName = cfg.Database
		}
		q = fmt.Sprintf("SELECT name, create_table_query FROM system.tables WHERE database = '%s' AND engine = 'View'", strings.ReplaceAll(dbName, "'", "''"))
	default:
		return out
	}
	qr, err := e.Query(ctx, cfg, q, 0)
	if err != nil || qr == nil {
		return out
	}
	for _, row := range qr.Rows {
		if len(row) < 2 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(queryCellString(row[0])))
		def := queryCellString(row[1])
		if name != "" {
			out[name] = def
		}
	}
	return out
}

func queryCellString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case float64:
		if math.Trunc(x) == x {
			return fmt.Sprintf("%.0f", x)
		}
	}
	return fmt.Sprint(v)
}
