package sqlexec

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
)

// ---- 结构同步（对比两张表的结构，生成可预览的 ALTER）----

// DiffItem 一条结构差异。
type DiffItem struct {
	Kind   string `json:"kind"`   // column / index / foreignKey
	Action string `json:"action"` // add / modify / drop
	Name   string `json:"name"`
	Detail string `json:"detail"` // 人读的说明
}

// DiffResult 结构对比结果。
type DiffResult struct {
	Source  TableRef      `json:"source"`
	Target  TableRef      `json:"target"`
	Items   []DiffItem    `json:"items"`
	Alter   *TableAlterReq `json:"alter"`
	Preview []string      `json:"preview"`
}

// TableRef 表引用。
type TableRef struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
}

// columnSignature 用于判断字段是否等价（只比较语义相关的项）。
func columnSignature(c ColumnChange) string {
	def := ""
	if c.Default != nil {
		def = *c.Default
	}
	return fmt.Sprintf("type=%s|len=%d|scale=%d|nullable=%v|pk=%v|default=%s|ai=%v|comment=%s|charset=%s|collation=%s|onupdate=%s",
		strings.ToLower(c.Type), c.Length, c.Scale, c.Nullable, c.PrimaryKey,
		def, c.AutoIncrement, c.Comment, c.Charset, c.Collation, c.OnUpdate)
}

func indexSignature(i IndexChange) string {
	return fmt.Sprintf("cols=%s|unique=%v|method=%s|where=%s",
		strings.Join(i.Columns, ","), i.Unique, i.Method, i.Where)
}

func fkSignature(f ForeignKeyChange) string {
	return fmt.Sprintf("%s->%s.%s|ondelete=%s|onupdate=%s",
		f.Column, f.RefTable, f.RefColumn, f.OnDelete, f.OnUpdate)
}

// DiffDefinitions 对比源表与目标表结构，生成差异清单与 ALTER 请求。
// dropExtra=false 时不删除目标表多出来的字段/索引（安全默认）。
func DiffDefinitions(src, dst *TableDefinition, dropExtra bool) *DiffResult {
	res := &DiffResult{
		Source: TableRef{Schema: src.Schema, Table: src.Table},
		Target: TableRef{Schema: dst.Schema, Table: dst.Table},
		Items:  []DiffItem{},
	}

	req := &TableAlterReq{
		Schema: dst.Schema,
		Table:  dst.Table,
		Columns:     []ColumnChange{},
		Indexes:     []IndexChange{},
		ForeignKeys: []ForeignKeyChange{},
	}

	srcCols := map[string]ColumnChange{}
	for _, c := range src.Columns {
		srcCols[strings.ToLower(c.Name)] = c
	}
	dstCols := map[string]ColumnChange{}
	for _, c := range dst.Columns {
		dstCols[strings.ToLower(c.Name)] = c
	}

	idx := 0
	names := make([]string, 0, len(srcCols))
	for name := range srcCols {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		sc := srcCols[name]
		dc, exists := dstCols[name]
		if !exists {
			sc.Index = idx
			idx++
			sc.Action = ActionAdd
			req.Columns = append(req.Columns, sc)
			res.Items = append(res.Items, DiffItem{
				Kind: "column", Action: "add", Name: sc.Name,
				Detail: fmt.Sprintf("目标表缺少字段 %s %s", sc.Name, columnTypeText(sc)),
			})
			continue
		}
		if columnSignature(sc) != columnSignature(dc) {
			sc.Index = idx
			idx++
			sc.Action = ActionModify
			sc.OldName = sc.Name
			req.Columns = append(req.Columns, sc)
			res.Items = append(res.Items, DiffItem{
				Kind: "column", Action: "modify", Name: sc.Name,
				Detail: fmt.Sprintf("字段 %s 定义不同：%s → %s",
					sc.Name, columnTypeText(dc), columnTypeText(sc)),
			})
		}
	}
	if dropExtra {
		extra := make([]string, 0)
		for name := range dstCols {
			if _, ok := srcCols[name]; !ok {
				extra = append(extra, name)
			}
		}
		sort.Strings(extra)
		for _, name := range extra {
			dc := dstCols[name]
			dc.Index = idx
			idx++
			dc.Action = ActionDrop
			req.Columns = append(req.Columns, dc)
			res.Items = append(res.Items, DiffItem{
				Kind: "column", Action: "drop", Name: dc.Name,
				Detail: fmt.Sprintf("目标表多出字段 %s，将被删除", dc.Name),
			})
		}
	}

	// 索引
	srcIx := map[string]IndexChange{}
	for _, i := range src.Indexes {
		srcIx[strings.ToLower(i.Name)] = i
	}
	dstIx := map[string]IndexChange{}
	for _, i := range dst.Indexes {
		dstIx[strings.ToLower(i.Name)] = i
	}
	ix := 0
	ixNames := make([]string, 0, len(srcIx))
	for n := range srcIx {
		ixNames = append(ixNames, n)
	}
	sort.Strings(ixNames)
	for _, n := range ixNames {
		si := srcIx[n]
		di, exists := dstIx[n]
		if !exists {
			si.Index = ix
			ix++
			si.Action = ActionAdd
			req.Indexes = append(req.Indexes, si)
			res.Items = append(res.Items, DiffItem{
				Kind: "index", Action: "add", Name: si.Name,
				Detail: fmt.Sprintf("目标表缺少索引 %s(%s)", si.Name, strings.Join(si.Columns, ", ")),
			})
			continue
		}
		if indexSignature(si) != indexSignature(di) {
			// 索引定义变化：先删后建
			di.Index = ix
			ix++
			di.Action = ActionDrop
			req.Indexes = append(req.Indexes, di)
			si.Index = ix
			ix++
			si.Action = ActionAdd
			req.Indexes = append(req.Indexes, si)
			res.Items = append(res.Items, DiffItem{
				Kind: "index", Action: "modify", Name: si.Name,
				Detail: fmt.Sprintf("索引 %s 定义不同，将重建", si.Name),
			})
		}
	}
	if dropExtra {
		extraIx := make([]string, 0)
		for n := range dstIx {
			if _, ok := srcIx[n]; !ok {
				extraIx = append(extraIx, n)
			}
		}
		sort.Strings(extraIx)
		for _, n := range extraIx {
			di := dstIx[n]
			di.Index = ix
			ix++
			di.Action = ActionDrop
			req.Indexes = append(req.Indexes, di)
			res.Items = append(res.Items, DiffItem{
				Kind: "index", Action: "drop", Name: di.Name,
				Detail: fmt.Sprintf("目标表多出索引 %s，将被删除", di.Name),
			})
		}
	}

	// 外键
	srcFk := map[string]ForeignKeyChange{}
	for _, f := range src.ForeignKeys {
		srcFk[strings.ToLower(f.Name)] = f
	}
	dstFk := map[string]ForeignKeyChange{}
	for _, f := range dst.ForeignKeys {
		dstFk[strings.ToLower(f.Name)] = f
	}
	fi := 0
	fkNames := make([]string, 0, len(srcFk))
	for n := range srcFk {
		fkNames = append(fkNames, n)
	}
	sort.Strings(fkNames)
	for _, n := range fkNames {
		sf := srcFk[n]
		df, exists := dstFk[n]
		if !exists {
			sf.Index = fi
			fi++
			sf.Action = ActionAdd
			req.ForeignKeys = append(req.ForeignKeys, sf)
			res.Items = append(res.Items, DiffItem{
				Kind: "foreignKey", Action: "add", Name: sf.Name,
				Detail: fmt.Sprintf("目标表缺少外键 %s(%s → %s.%s)",
					sf.Name, sf.Column, sf.RefTable, sf.RefColumn),
			})
			continue
		}
		if fkSignature(sf) != fkSignature(df) {
			df.Index = fi
			fi++
			df.Action = ActionDrop
			req.ForeignKeys = append(req.ForeignKeys, df)
			sf.Index = fi
			fi++
			sf.Action = ActionAdd
			req.ForeignKeys = append(req.ForeignKeys, sf)
			res.Items = append(res.Items, DiffItem{
				Kind: "foreignKey", Action: "modify", Name: sf.Name,
				Detail: fmt.Sprintf("外键 %s 定义不同，将重建", sf.Name),
			})
		}
	}

	res.Alter = req
	return res
}

// columnTypeText 字段类型的人读描述（长度/可空）。
func columnTypeText(c ColumnChange) string {
	t := strings.ToLower(c.Type)
	if c.Length > 0 {
		if c.Scale > 0 {
			t += fmt.Sprintf("(%d,%d)", c.Length, c.Scale)
		} else {
			t += fmt.Sprintf("(%d)", c.Length)
		}
	}
	if !c.Nullable {
		t += " NOT NULL"
	}
	return t
}

// ---- 数据同步 ----

// SyncDataReq 数据同步请求。
type SyncDataReq struct {
	Source      TableRef `json:"source"`
	Target      TableRef `json:"target"`
	Mode        string   `json:"mode"` // upsert（默认） / insert
	KeyColumns  []string `json:"keyColumns"`
	BatchSize   int      `json:"batchSize"`
	MaxRows     int      `json:"maxRows"`
	DryRun      bool     `json:"dryRun"`
}

// SyncDataResult 数据同步结果。
type SyncDataResult struct {
	Read      int      `json:"read"`
	Applied   int      `json:"applied"`
	Failed    int      `json:"failed"`
	KeyColumn []string `json:"keyColumns"`
	Columns   []string `json:"columns"`
	ElapsedMs int64    `json:"elapsedMs"`
	DryRun    bool     `json:"dryRun"`
	Preview   []string `json:"preview"`
	Errors    []string `json:"errors"`
}

// SyncData 按主键把源表数据同步到目标表。
// 只同步两边同名的字段；upsert 依赖主键或指定键列。
func (e *Executor) SyncData(ctx context.Context, cfg *conn.ConnConfig, req *SyncDataReq) (*SyncDataResult, error) {
	if req.Source.Table == "" || req.Target.Table == "" {
		return nil, fmt.Errorf("源表与目标表都要指定")
	}
	if req.Mode == "" {
		req.Mode = "upsert"
	}
	if req.BatchSize <= 0 || req.BatchSize > 2000 {
		req.BatchSize = 500
	}
	if req.MaxRows <= 0 {
		req.MaxRows = 50000
	}

	srcCols, err := e.Columns(ctx, cfg, req.Source.Schema, req.Source.Table)
	if err != nil {
		return nil, fmt.Errorf("读取源表字段失败：%w", err)
	}
	dstCols, err := e.Columns(ctx, cfg, req.Target.Schema, req.Target.Table)
	if err != nil {
		return nil, fmt.Errorf("读取目标表字段失败：%w", err)
	}
	dstByName := map[string]bool{}
	pkOfTarget := []string{}
	for _, c := range dstCols {
		dstByName[strings.ToLower(c.Name)] = true
		if c.PrimaryKey {
			pkOfTarget = append(pkOfTarget, c.Name)
		}
	}

	cols := make([]string, 0, len(srcCols))
	for _, c := range srcCols {
		if dstByName[strings.ToLower(c.Name)] {
			cols = append(cols, c.Name)
		}
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("源表与目标表没有同名字段，无法同步")
	}

	key := append([]string{}, req.KeyColumns...)
	if len(key) == 0 {
		key = pkOfTarget
	}
	if req.Mode == "upsert" && len(key) == 0 {
		return nil, fmt.Errorf("目标表没有主键，请指定键列后再做 upsert（或改用 insert 方式）")
	}

	result := &SyncDataResult{
		DryRun: req.DryRun, KeyColumn: key, Columns: cols,
		Preview: []string{}, Errors: []string{},
	}
	start := time.Now()

	srcTable := qualifySync(cfg.Type, req.Source.Schema, req.Source.Table)
	dstTable := qualifySync(cfg.Type, req.Target.Schema, req.Target.Table)

	for offset := 0; offset < req.MaxRows; offset += req.BatchSize {
		sel := fmt.Sprintf("SELECT %s FROM %s LIMIT %d OFFSET %d",
			joinQuoted(cfg.Type, cols), srcTable, req.BatchSize, offset)
		rs, qerr := e.Query(ctx, cfg, sel, req.BatchSize)
		if qerr != nil {
			return nil, fmt.Errorf("读取源表数据失败：%w", qerr)
		}
		if len(rs.Rows) == 0 {
			break
		}
		for _, row := range rs.Rows {
			result.Read++
			stmt, berr := BuildSyncStatement(cfg.Type, dstTable, cols, key, row, req.Mode)
			if berr != nil {
				result.Failed++
				if len(result.Errors) < 20 {
					result.Errors = append(result.Errors, berr.Error())
				}
				continue
			}
			if req.DryRun {
				if len(result.Preview) < 20 {
					result.Preview = append(result.Preview, stmt)
				}
				result.Applied++
				continue
			}
			if _, eerr := e.Exec(ctx, cfg, stmt); eerr != nil {
				result.Failed++
				if len(result.Errors) < 20 {
					result.Errors = append(result.Errors, eerr.Error())
				}
				continue
			}
			result.Applied++
		}
		if len(rs.Rows) < req.BatchSize {
			break
		}
	}

	result.ElapsedMs = time.Since(start).Milliseconds()
	return result, nil
}

// BuildSyncStatement 生成一行数据的写入语句（upsert / insert）。
func BuildSyncStatement(typ conn.ConnType, table string, cols, keys []string, row []any, mode string) (string, error) {
	if len(cols) != len(row) {
		return "", fmt.Errorf("字段数与数据列数不一致（%d vs %d）", len(cols), len(row))
	}
	vals := make([]string, len(row))
	for i, v := range row {
		vals[i] = literalFor(v)
	}
	quoted := joinQuoted(typ, cols)

	switch typ {
	case conn.TypeMySQL:
		sqlText := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, quoted, strings.Join(vals, ", "))
		if mode != "insert" {
			sets := make([]string, 0, len(cols))
			isKey := map[string]bool{}
			for _, k := range keys {
				isKey[strings.ToLower(k)] = true
			}
			for _, c := range cols {
				if isKey[strings.ToLower(c)] {
					continue
				}
				q := "`" + strings.ReplaceAll(c, "`", "``") + "`"
				sets = append(sets, fmt.Sprintf("%s = VALUES(%s)", q, q))
			}
			if len(sets) == 0 {
				return sqlText, nil
			}
			sqlText += " ON DUPLICATE KEY UPDATE " + strings.Join(sets, ", ")
		}
		return sqlText, nil

	case conn.TypePostgres:
		sqlText := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, quoted, strings.Join(vals, ", "))
		if mode != "insert" && len(keys) > 0 {
			sets := make([]string, 0, len(cols))
			isKey := map[string]bool{}
			for _, k := range keys {
				isKey[strings.ToLower(k)] = true
			}
			for _, c := range cols {
				if isKey[strings.ToLower(c)] {
					continue
				}
				q := `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
				sets = append(sets, fmt.Sprintf("%s = EXCLUDED.%s", q, q))
			}
			conflict := "(" + joinQuoted(typ, keys) + ")"
			if len(sets) == 0 {
				sqlText += fmt.Sprintf(" ON CONFLICT %s DO NOTHING", conflict)
			} else {
				sqlText += fmt.Sprintf(" ON CONFLICT %s DO UPDATE SET %s", conflict, strings.Join(sets, ", "))
			}
		}
		return sqlText, nil

	case conn.TypeDM:
		// 达梦用 MERGE 实现 upsert：源为一行伪表
		selVals := make([]string, len(cols))
		for i, c := range cols {
			selVals[i] = fmt.Sprintf("%s AS %s", vals[i], `"`+strings.ReplaceAll(c, `"`, `""`)+`"`)
		}
		if mode == "insert" || len(keys) == 0 {
			return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, quoted, strings.Join(vals, ", ")), nil
		}
		on := make([]string, 0, len(keys))
		for _, k := range keys {
			q := `"` + strings.ReplaceAll(k, `"`, `""`) + `"`
			on = append(on, fmt.Sprintf("t.%s = s.%s", q, q))
		}
		isKey := map[string]bool{}
		for _, k := range keys {
			isKey[strings.ToLower(k)] = true
		}
		setList := make([]string, 0, len(cols))
		insCols := make([]string, 0, len(cols))
		insVals := make([]string, 0, len(cols))
		for _, c := range cols {
			q := `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
			insCols = append(insCols, q)
			insVals = append(insVals, "s."+q)
			if !isKey[strings.ToLower(c)] {
				setList = append(setList, fmt.Sprintf("t.%s = s.%s", q, q))
			}
		}
		if len(setList) == 0 {
			// 只同步键列：命中即无需更新
			return fmt.Sprintf("MERGE INTO %s t USING (SELECT %s FROM DUAL) s ON (%s) WHEN NOT MATCHED THEN INSERT (%s) VALUES (%s)",
				table, strings.Join(selVals, ", "), strings.Join(on, " AND "),
				strings.Join(insCols, ", "), strings.Join(insVals, ", ")), nil
		}
		return fmt.Sprintf("MERGE INTO %s t USING (SELECT %s FROM DUAL) s ON (%s) WHEN MATCHED THEN UPDATE SET %s WHEN NOT MATCHED THEN INSERT (%s) VALUES (%s)",
			table, strings.Join(selVals, ", "), strings.Join(on, " AND "),
			strings.Join(setList, ", "), strings.Join(insCols, ", "), strings.Join(insVals, ", ")), nil
	}
	return "", fmt.Errorf("连接类型 %s 不支持数据同步", typ)
}

func joinQuoted(typ conn.ConnType, names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		if typ == conn.TypeMySQL {
			out[i] = "`" + strings.ReplaceAll(n, "`", "``") + "`"
		} else {
			out[i] = `"` + strings.ReplaceAll(n, `"`, `""`) + `"`
		}
	}
	return strings.Join(out, ", ")
}

func qualifySync(typ conn.ConnType, schema, table string) string {
	if schema == "" {
		return joinQuoted(typ, []string{table})
	}
	return joinQuoted(typ, []string{schema}) + "." + joinQuoted(typ, []string{table})
}

// literalFor 值转 SQL 字面量：大整数/小数走字符串形式的原样输出，避免精度丢失。
func literalFor(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		return fmt.Sprintf("%v", x)
	case int64:
		return fmt.Sprintf("%d", x)
	case time.Time:
		return "'" + x.Format("2006-01-02 15:04:05") + "'"
	}
	s := fmt.Sprint(v)
	// 结果集里的时间列会被统一成 RFC3339（2025-06-24T10:27:33Z），
	// 直接回写 MySQL/达梦会报 "Incorrect datetime value"，这里转成库认识的格式。
	if t, ok := parseTimeLiteral(s); ok {
		return "'" + t + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// parseTimeLiteral 识别 RFC3339 / ISO8601 时间串，返回 "2006-01-02 15:04:05[.fff]"。
// 带时区的按 UTC 落库（结果集本来就从 UTC 转出来的），不带时区的原样保留。
func parseTimeLiteral(s string) (string, bool) {
	if len(s) < 19 || s[4] != '-' || s[7] != '-' {
		return "", false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		if t.Nanosecond() != 0 {
			return t.UTC().Format("2006-01-02 15:04:05.999"), true
		}
		return t.UTC().Format("2006-01-02 15:04:05"), true
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.Format("2006-01-02 15:04:05.999"), true
		}
	}
	return "", false
}
