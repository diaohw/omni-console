package sqlexec

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// GeneratedRow 一行生成的数据（与 Columns 顺序一致）。
type GeneratedRow []any

// GeneratedData 测试数据生成结果（仅描述生成行；落库由调用方决定）。
type GeneratedData struct {
	Columns     []string       `json:"columns"`
	ColumnTypes []string       `json:"columnTypes"`
	Rows        []GeneratedRow `json:"rows"`
	Seed        int64          `json:"seed"`
}

// GenerateTableRows 按表字段元数据生成 rows 行测试数据（纯本地，不访问数据库数据）。
// 自动跳过自增列与生成列；无主键时也会按列类型生成可读的示例值。
func (e *Executor) GenerateTableRows(ctx context.Context, cfg *conn.ConnConfig, schema, table string, rows int, seed int64) (*GeneratedData, error) {
	if rows <= 0 {
		rows = 10
	}
	if rows > 5000 {
		return nil, fmt.Errorf("单次最多生成 5000 行，当前请求 %d 行", rows)
	}
	cols, err := e.Columns(ctx, cfg, schema, table)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("表 %s 没有字段", table)
	}
	var writable []dialect.ColumnMeta
	for _, c := range cols {
		if c.AutoIncrement || strings.TrimSpace(c.Generated) != "" {
			continue
		}
		writable = append(writable, c)
	}
	if len(writable) == 0 {
		return nil, fmt.Errorf("表 %s 的列全部为自增或生成列，无法生成测试数据", table)
	}
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	rnd := rand.New(rand.NewSource(seed))
	names := make([]string, len(writable))
	types := make([]string, len(writable))
	for i, c := range writable {
		names[i] = c.Name
		types[i] = columnDataTypeText(c)
	}

	outRows := make([]GeneratedRow, 0, rows)
	for i := 0; i < rows; i++ {
		row := make(GeneratedRow, len(writable))
		for ci, c := range writable {
			row[ci] = generateColumnValue(c, i, rnd)
		}
		outRows = append(outRows, row)
	}
	return &GeneratedData{Columns: names, ColumnTypes: types, Rows: outRows, Seed: seed}, nil
}

func generateColumnValue(c dialect.ColumnMeta, rowIdx int, rnd *rand.Rand) any {
	raw := strings.ToLower(strings.TrimSpace(c.RawType))
	if raw == "" {
		raw = strings.ToLower(strings.TrimSpace(c.DataType))
	}
	base := raw
	if i := strings.IndexByte(base, '('); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	base = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(base, "nullable("), "lowcardinality("))
	if strings.HasPrefix(base, "nullable(") {
		base = strings.TrimSpace(strings.TrimPrefix(base, "nullable("))
	}
	// 去掉 ClickHouse Nullable(...) 的尾部括号
	base = strings.TrimRight(base, ") ")

	name := strings.ToLower(c.Name)
	switch {
	case strings.Contains(base, "bool") || base == "bit" || base == "uint8" && strings.Contains(name, "flag"):
		return rnd.Intn(2) == 1
	case base == "uuid":
		return fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x",
			rnd.Uint32(), uint16(rnd.Intn(65536)), uint16(0x4000|rnd.Intn(0x1000)), uint16(0x8000|rnd.Intn(0x1000)), rnd.Uint64()&0xffffffffffff)
	case strings.Contains(base, "json"):
		return fmt.Sprintf(`{"seed":%d,"row":%d,"name":"sample"}`, rnd.Int63(), rowIdx+1)
	case strings.Contains(base, "bytea") || strings.Contains(base, "blob") || strings.Contains(base, "binary"):
		return fmt.Sprintf("binary-%d", rowIdx+1)
	case strings.Contains(base, "timestamp") || strings.Contains(base, "datetime"):
		// ClickHouse DateTime / DateTime64 用 RFC3339 可被驱动正确解析
		baseTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rowIdx) * time.Hour)
		return baseTime.Format("2006-01-02 15:04:05")
	case base == "date":
		return time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, rowIdx).Format("2006-01-02")
	case base == "time":
		return time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rowIdx) * time.Minute).Format("15:04:05")
	case strings.Contains(base, "decimal") || strings.Contains(base, "numeric") || base == "number":
		v := float64(10+rowIdx*7%1000) + float64(rnd.Intn(100))/100
		if c.Scale > 0 && c.Scale <= 6 {
			pow := 1.0
			for i := 0; i < c.Scale; i++ {
				pow *= 10
			}
			v = float64(int64(v*pow)) / pow
		}
		return v
	case strings.Contains(base, "double") || strings.Contains(base, "float") || strings.Contains(base, "real") || base == "float64" || base == "float32":
		return float64(10+rowIdx) + rnd.Float64()
	case strings.Contains(base, "int") || strings.Contains(base, "serial") || base == "number":
		return rowIdx + 1
	case strings.Contains(base, "char") || strings.Contains(base, "text") || strings.Contains(base, "string") || strings.Contains(base, "clob"):
		var s string
		switch {
		case strings.Contains(name, "email"):
			s = fmt.Sprintf("user%04d@example.com", rowIdx+1)
		case strings.Contains(name, "phone") || strings.Contains(name, "mobile") || strings.Contains(name, "tel"):
			s = fmt.Sprintf("138%08d", (rowIdx+1)%100000000)
		case strings.Contains(name, "name"):
			s = fmt.Sprintf("测试用户%d", rowIdx+1)
		case strings.Contains(name, "code") || strings.Contains(name, "no"):
			s = fmt.Sprintf("CODE%05d", rowIdx+1)
		case strings.Contains(name, "url"):
			s = fmt.Sprintf("https://example.com/item/%d", rowIdx+1)
		case strings.Contains(name, "address"):
			s = fmt.Sprintf("北京市朝阳区示例路 %d 号", rowIdx+1)
		default:
			s = fmt.Sprintf("sample_%s_%d", c.Name, rowIdx+1)
		}
		if c.Length > 0 && len([]rune(s)) > c.Length {
			s = string([]rune(s)[:c.Length])
		}
		return s
	default:
		if c.PrimaryKey {
			return rowIdx + 1
		}
		return fmt.Sprintf("value_%d", rowIdx+1)
	}
}

// BuildGeneratedInsertSQL 将生成数据按目标方言拼成 INSERT 预览语句（多行合并为单条）。
func BuildGeneratedInsertSQL(typ conn.ConnType, schema, table string, data *GeneratedData) ([]string, error) {
	if data == nil || len(data.Rows) == 0 {
		return nil, nil
	}
	tbl := qualified(typ, schema, table)
	var qcols []string
	for _, c := range data.Columns {
		qcols = append(qcols, identifierForSQL(typ, c))
	}
	colList := strings.Join(qcols, ", ")
	stmts := make([]string, 0, len(data.Rows))
	const batch = 100
	for start := 0; start < len(data.Rows); start += batch {
		end := start + batch
		if end > len(data.Rows) {
			end = len(data.Rows)
		}
		groups := make([]string, 0, end-start)
		for _, row := range data.Rows[start:end] {
			vals := make([]string, len(row))
			for i, v := range row {
				vals[i] = LiteralFor(typ, v)
			}
			groups = append(groups, "("+strings.Join(vals, ", ")+")")
		}
		stmts = append(stmts, fmt.Sprintf("INSERT INTO %s (%s) VALUES\n%s", tbl, colList, strings.Join(groups, ",\n")))
	}
	return stmts, nil
}

func identifierForSQL(typ conn.ConnType, name string) string {
	switch typ {
	case conn.TypeMySQL, conn.TypeClickHouse:
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	default:
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
}
