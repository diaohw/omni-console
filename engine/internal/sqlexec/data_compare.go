package sqlexec

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// DataCompareRow 一条行差异。
type DataCompareRow struct {
	KeyID   string         `json:"keyId"`
	Key     map[string]any `json:"key"`
	Action  string         `json:"action"` // insert / update / delete
	Changed []string       `json:"changed"`
	Source  map[string]any `json:"source,omitempty"`
	Target  map[string]any `json:"target,omitempty"`
	SQL     string         `json:"sql"`
}

type DataCompareCounts struct {
	SourceRows int `json:"sourceRows"`
	TargetRows int `json:"targetRows"`
	Insert     int `json:"insert"`
	Update     int `json:"update"`
	Delete     int `json:"delete"`
	Same       int `json:"same"`
}

// DataCompareResult 数据差异对比结果。
type DataCompareResult struct {
	KeyColumns      []string          `json:"keyColumns"`
	Columns         []string          `json:"columns"`
	SourceTruncated bool              `json:"sourceTruncated"`
	TargetTruncated bool              `json:"targetTruncated"`
	Counts          DataCompareCounts `json:"counts"`
	Rows            []DataCompareRow  `json:"rows"`
	Statements      []string          `json:"statements"`
	Warnings        []string          `json:"warnings,omitempty"`
}

type dcRow struct {
	vals []any
	key  map[string]any
}

func canonicalCompareVal(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case []byte:
		return "s:" + string(x)
	case string:
		return "s:" + x
	case time.Time:
		return "t:" + x.UTC().Format(time.RFC3339Nano)
	case bool:
		if x {
			return "b:1"
		}
		return "b:0"
	case int:
		return fmt.Sprintf("n:%g", float64(x))
	case int8:
		return fmt.Sprintf("n:%g", float64(x))
	case int16:
		return fmt.Sprintf("n:%g", float64(x))
	case int32:
		return fmt.Sprintf("n:%g", float64(x))
	case int64:
		return fmt.Sprintf("n:%g", float64(x))
	case uint:
		return fmt.Sprintf("n:%g", float64(x))
	case uint8:
		return fmt.Sprintf("n:%g", float64(x))
	case uint16:
		return fmt.Sprintf("n:%g", float64(x))
	case uint32:
		return fmt.Sprintf("n:%g", float64(x))
	case uint64:
		return fmt.Sprintf("n:%g", float64(x))
	case float32:
		return fmt.Sprintf("n:%g", float64(x))
	case float64:
		return fmt.Sprintf("n:%g", x)
	default:
		if b, err := json.Marshal(v); err == nil {
			return "j:" + string(b)
		}
		return fmt.Sprintf("v:%v", v)
	}
}

func timeLayoutForPrecision(precision int) string {
	if precision <= 0 {
		return "2006-01-02 15:04:05"
	}
	if precision > 9 {
		precision = 9
	}
	return "2006-01-02 15:04:05." + strings.Repeat("0", precision)
}

func parseTimeValue(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, true
	case string:
		return parseTimeString(x)
	case []byte:
		return parseTimeString(string(x))
	}
	return time.Time{}, false
}

func parseTimeString(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func columnPrecision(typ conn.ConnType, c dialect.ColumnMeta) int {
	p := c.Length
	switch typ {
	case conn.TypeMySQL:
		if p < 0 {
			p = 0
		}
		return p
	case conn.TypePostgres, conn.TypeDM:
		if p <= 0 {
			return 6
		}
		return p
	default:
		if p < 0 {
			return 0
		}
		return p
	}
}

// compareValuesEqual 比较源/目标同名列的值；时间列按目标列的小数秒精度归一，
// 避免源端更高精度时间写入目标后被截断/四舍五入导致反复判定为差异。
func compareValuesEqual(a, b any, srcCol dialect.ColumnMeta, dstType conn.ConnType, dstCol dialect.ColumnMeta) bool {
	if canonicalCompareVal(a) == canonicalCompareVal(b) {
		return true
	}
	ct := strings.ToLower(srcCol.DataType)
	if !strings.Contains(ct, "time") && !strings.Contains(ct, "date") {
		return false
	}
	ta, oka := parseTimeValue(a)
	tb, okb := parseTimeValue(b)
	if !oka || !okb {
		return false
	}
	precision := columnPrecision(dstType, dstCol)
	unit := time.Second
	for i := 0; i < precision && unit > 1; i++ {
		unit /= 10
	}
	ta = ta.Round(unit).UTC()
	tb = tb.Round(unit).UTC()
	layout := timeLayoutForPrecision(precision)
	return ta.Format(layout) == tb.Format(layout)
}

func plainCompareVal(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	default:
		return v
	}
}

func readTableRows(ctx context.Context, e *Executor, cfg *conn.ConnConfig, schema, table string, cols []dialect.ColumnMeta, keys []string, maxRows int) ([]dcRow, bool, error) {
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, false, err
	}
	qcols := make([]string, len(cols))
	colIdx := map[string]int{}
	for i, c := range cols {
		qcols[i] = d.EscapeIdent(c.Name)
		colIdx[snapKey(c.Name)] = i
	}
	ref := qualified(cfg.Type, schema, table)
	q := fmt.Sprintf("SELECT %s FROM %s", strings.Join(qcols, ", "), ref)
	q = d.Paginate(q, 0, maxRows+1)
	qr, err := e.Query(ctx, cfg, q, maxRows+1)
	if err != nil {
		return nil, false, err
	}
	keyIndexes := make([]int, len(keys))
	for i, k := range keys {
		idx, ok := colIdx[snapKey(k)]
		if !ok {
			return nil, false, fmt.Errorf("表 %s 缺少键列 %s", table, k)
		}
		keyIndexes[i] = idx
	}
	truncated := false
	rows := qr.Rows
	if len(rows) > maxRows {
		truncated = true
		rows = rows[:maxRows]
	}
	out := make([]dcRow, 0, len(rows))
	for _, row := range rows {
		km := make(map[string]any, len(keys))
		for i, k := range keys {
			var v any
			if keyIndexes[i] < len(row) {
				v = row[keyIndexes[i]]
			}
			km[k] = plainCompareVal(v)
		}
		vals := make([]any, len(row))
		copy(vals, row)
		out = append(out, dcRow{vals: vals, key: km})
	}
	return out, truncated, nil
}

// CompareTableData 按键比较源表与目标表的行数据，生成 INSERT/UPDATE/DELETE 同步 SQL 预览。
func (e *Executor) CompareTableData(
	ctx context.Context,
	srcCfg, dstCfg *conn.ConnConfig,
	srcSchema, srcTable, dstSchema, dstTable string,
	keyColumns []string, maxRows int,
) (*DataCompareResult, error) {
	if srcTable == "" || dstTable == "" {
		return nil, errors.New("请选择源表和目标表")
	}
	if maxRows <= 0 {
		maxRows = 500
	}
	if maxRows > 5000 {
		maxRows = 5000
	}
	srcCols, err := e.Columns(ctx, srcCfg, srcSchema, srcTable)
	if err != nil {
		return nil, fmt.Errorf("读取源表字段失败: %w", err)
	}
	dstCols, err := e.Columns(ctx, dstCfg, dstSchema, dstTable)
	if err != nil {
		return nil, fmt.Errorf("读取目标表字段失败: %w", err)
	}
	dstSet := map[string]bool{}
	dstColByName := map[string]dialect.ColumnMeta{}
	for _, c := range dstCols {
		dstSet[snapKey(c.Name)] = true
		dstColByName[snapKey(c.Name)] = c
	}
	// 两边同名字段参与对比
	var cols []dialect.ColumnMeta
	colNames := []string{}
	srcNameByKey := map[string]string{}
	for _, c := range srcCols {
		if !dstSet[snapKey(c.Name)] {
			continue
		}
		cols = append(cols, c)
		colNames = append(colNames, c.Name)
		srcNameByKey[snapKey(c.Name)] = c.Name
	}
	if len(cols) == 0 {
		return nil, errors.New("源表与目标表没有同名字段")
	}
	res := &DataCompareResult{
		Columns: colNames, Rows: []DataCompareRow{}, Statements: []string{}, Warnings: []string{},
	}
	// 键列
	var keys []string
	if len(keyColumns) == 0 {
		for _, c := range cols {
			if c.PrimaryKey {
				keys = append(keys, c.Name)
			}
		}
	}
	if len(keys) == 0 {
		for _, k := range keyColumns {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			actual, ok := srcNameByKey[snapKey(k)]
			if !ok {
				return nil, fmt.Errorf("键列 %s 不在两边同名字段中", k)
			}
			keys = append(keys, actual)
		}
	} else if len(keyColumns) > 0 {
		// 显式键列优先
		keys = keys[:0]
		for _, k := range keyColumns {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			actual, ok := srcNameByKey[snapKey(k)]
			if !ok {
				return nil, fmt.Errorf("键列 %s 不在两边同名字段中", k)
			}
			keys = append(keys, actual)
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("未找到主键，请显式指定键列（逗号分隔）")
	}
	res.KeyColumns = keys

	srcRows, srcTrunc, err := readTableRows(ctx, e, srcCfg, srcSchema, srcTable, cols, keys, maxRows)
	if err != nil {
		return nil, fmt.Errorf("读取源表数据失败: %w", err)
	}
	dstRows, dstTrunc, err := readTableRows(ctx, e, dstCfg, dstSchema, dstTable, cols, keys, maxRows)
	if err != nil {
		return nil, fmt.Errorf("读取目标表数据失败: %w", err)
	}
	res.SourceTruncated, res.TargetTruncated = srcTrunc, dstTrunc
	if srcTrunc || dstTrunc {
		res.Warnings = append(res.Warnings, fmt.Sprintf("数据超过单侧 %d 行上限，仅对比前 %d 行", maxRows, maxRows))
	}

	srcMap := map[string]dcRow{}
	dstMap := map[string]dcRow{}
	var keyOrder []string
	keySeen := map[string]bool{}
	addKey := func(km map[string]any) string {
		kb, _ := json.Marshal(km)
		id := string(kb)
		if !keySeen[id] {
			keySeen[id] = true
			keyOrder = append(keyOrder, id)
		}
		return id
	}
	for _, r := range srcRows {
		id := addKey(r.key)
		srcMap[id] = r
	}
	for _, r := range dstRows {
		id := addKey(r.key)
		dstMap[id] = r
	}
	// 按键值排序保证输出稳定
	sort.SliceStable(keyOrder, func(i, j int) bool { return keyOrder[i] < keyOrder[j] })

	d, err := dialect.MustGet(dstCfg.Type)
	if err != nil {
		return nil, err
	}
	dstRef := qualified(dstCfg.Type, dstSchema, dstTable)
	srcIdxByKey := map[string]int{}
	for i, c := range cols {
		srcIdxByKey[snapKey(c.Name)] = i
	}
	keyIdx := make([]int, len(keys))
	for i, k := range keys {
		keyIdx[i] = srcIdxByKey[snapKey(k)]
	}
	rowMap := func(vals []any) map[string]any {
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			if i < len(vals) {
				m[c.Name] = plainCompareVal(vals[i])
			}
		}
		return m
	}
	whereClause := func(vals []any) string {
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = fmt.Sprintf("%s = %s", d.EscapeIdent(k), LiteralFor(dstCfg.Type, valuesAt(vals, keyIdx[i])))
		}
		return strings.Join(parts, " AND ")
	}
	escapeSetting := ""
	if dstCfg.Type == conn.TypeClickHouse {
		escapeSetting = " SETTINGS mutations_sync = 1"
	}

	res.Counts.SourceRows = len(srcRows)
	res.Counts.TargetRows = len(dstRows)
	for _, id := range keyOrder {
		sr, sok := srcMap[id]
		dr, dok := dstMap[id]
		row := DataCompareRow{KeyID: id, Changed: []string{}}
		if sok {
			row.Key = sr.key
			row.Source = rowMap(sr.vals)
		} else {
			row.Key = dr.key
		}
		if dok {
			row.Target = rowMap(dr.vals)
		}
		switch {
		case sok && !dok:
			row.Action = "insert"
			colSQL := make([]string, len(cols))
			valSQL := make([]string, len(cols))
			for i, c := range cols {
				colSQL[i] = d.EscapeIdent(c.Name)
				valSQL[i] = LiteralFor(dstCfg.Type, valuesAt(sr.vals, i))
			}
			row.SQL = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", dstRef, strings.Join(colSQL, ", "), strings.Join(valSQL, ", "))
			res.Counts.Insert++
		case !sok && dok:
			row.Action = "delete"
			row.SQL = fmt.Sprintf("DELETE FROM %s WHERE %s", dstRef, whereClause(dr.vals))
			if dstCfg.Type == conn.TypeClickHouse {
				row.SQL = fmt.Sprintf("ALTER TABLE %s DELETE WHERE %s%s", dstRef, whereClause(dr.vals), escapeSetting)
			}
			res.Counts.Delete++
		case sok && dok:
			changed := []string{}
			changedIdx := []int{}
			for i, c := range cols {
				isKey := false
				for _, k := range keys {
					if strings.EqualFold(k, c.Name) {
						isKey = true
						break
					}
				}
				if isKey {
					continue
				}
				if !compareValuesEqual(valuesAt(sr.vals, i), valuesAt(dr.vals, i), c, dstCfg.Type, dstColByName[snapKey(c.Name)]) {
					changed = append(changed, c.Name)
					changedIdx = append(changedIdx, i)
				}
			}
			row.Changed = changed
			if len(changed) == 0 {
				res.Counts.Same++
				continue
			}
			row.Action = "update"
			sets := make([]string, len(changedIdx))
			for i, ci := range changedIdx {
				sets[i] = fmt.Sprintf("%s = %s", d.EscapeIdent(cols[ci].Name), LiteralFor(dstCfg.Type, valuesAt(sr.vals, ci)))
			}
			if dstCfg.Type == conn.TypeClickHouse {
				row.SQL = fmt.Sprintf("ALTER TABLE %s UPDATE %s WHERE %s%s", dstRef, strings.Join(sets, ", "), whereClause(sr.vals), escapeSetting)
			} else {
				row.SQL = fmt.Sprintf("UPDATE %s SET %s WHERE %s", dstRef, strings.Join(sets, ", "), whereClause(sr.vals))
			}
			res.Counts.Update++
		}
		if row.Action != "" {
			res.Rows = append(res.Rows, row)
			res.Statements = append(res.Statements, row.SQL)
		}
	}
	return res, nil
}

func valuesAt(vals []any, idx int) any {
	if idx < 0 || idx >= len(vals) {
		return nil
	}
	return vals[idx]
}

// DataApplyStatementResult 数据同步单条语句执行结果。
type DataApplyStatementResult struct {
	Index  int    `json:"index"`
	SQL    string `json:"sql"`
	Status string `json:"status"` // applied / failed / skipped / rolled_back
	Error  string `json:"error,omitempty"`
}

// DataApplyResult 数据同步执行结果。
type DataApplyResult struct {
	Success       bool                       `json:"success"`
	Transactional bool                       `json:"transactional"`
	RolledBack    bool                       `json:"rolledBack"`
	Total         int                        `json:"total"`
	Applied       int                        `json:"applied"`
	Failed        int                        `json:"failed"`
	Results       []DataApplyStatementResult `json:"results"`
}

// ApplyDataSyncStatements 在目标连接执行数据同步语句；事务型数据库支持整体提交/回滚。
func (e *Executor) ApplyDataSyncStatements(ctx context.Context, cfg *conn.ConnConfig, statements []string) (*DataApplyResult, error) {
	transactional := cfg.Type != conn.TypeClickHouse
	out := &DataApplyResult{
		Transactional: transactional, Total: len(statements),
		Results: make([]DataApplyStatementResult, len(statements)),
	}
	for i, stmt := range statements {
		out.Results[i] = DataApplyStatementResult{Index: i, SQL: stmt, Status: "skipped"}
	}
	if len(statements) == 0 {
		out.Success = true
		return out, nil
	}
	if !transactional {
		for i, stmt := range statements {
			if ctx.Err() != nil {
				out.Failed = len(statements) - i
				return out, ctx.Err()
			}
			_, err := e.Exec(ctx, cfg, stmt)
			if err != nil {
				out.Results[i].Status = "failed"
				out.Results[i].Error = err.Error()
				out.Failed = len(statements) - i
				for j := i + 1; j < len(statements); j++ {
					out.Results[j].Status = "skipped"
				}
				out.Success = false
				return out, nil
			}
			out.Results[i].Status = "applied"
			out.Applied++
		}
		out.Success = true
		return out, nil
	}
	db, err := e.GetDB(cfg)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	for i, stmt := range statements {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			out.Results[i].Status = "failed"
			out.Results[i].Error = err.Error()
			out.Failed = 1
			for j := 0; j < i; j++ {
				if out.Results[j].Status == "applied" {
					out.Results[j].Status = "rolled_back"
					out.Results[j].Error = "事务已回滚，本项变更未生效"
				}
			}
			for j := i + 1; j < len(statements); j++ {
				out.Results[j].Status = "skipped"
			}
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				return out, fmt.Errorf("回滚失败: %w", rbErr)
			}
			out.RolledBack = true
			out.Success = false
			out.Applied = 0
			return out, nil
		}
		out.Results[i].Status = "applied"
		out.Applied++
	}
	if err := tx.Commit(); err != nil {
		for i := range out.Results {
			if out.Results[i].Status == "applied" {
				out.Results[i].Status = "failed"
				out.Results[i].Error = "事务提交失败: " + err.Error()
			}
		}
		out.Success = false
		out.Applied = 0
		out.Failed = len(statements)
		return out, nil
	}
	out.Success = true
	return out, nil
}
