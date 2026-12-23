package influxdb

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// QueryResult 是一次 Flux 查询的表格化结果。
//
// Columns 是所有表的数据列并集（按首次出现顺序，已去掉空占位列与 result/table）；
// Rows 中不同表缺失的列统一补 null。
type QueryResult struct {
	Columns    []string `json:"columns"`
	Rows       []Record `json:"rows"`
	RowCount   int      `json:"rowCount"`
	DurationMs int64    `json:"durationMs"`
}

// Record 是查询结果中的一行，键为列名。
type Record map[string]any

// csvField 描述某一列在原始 CSV 记录中的下标以及该列的注解。
type csvField struct {
	name       string
	rawIndex   int
	datatype   string
	defaultVal string
}

// csvTable 是当前表头对应的列定义；isError 表示这是 Flux 运行时错误表。
type csvTable struct {
	fields  []csvField
	isError bool
}

// parseAnnotatedCSV 解析 Flux 的 annotated CSV（dialect：header / datatype / group / default）。
//
// 规则说明：
//   - 每张表前可能带 #datatype / #group / #default 注解行，注解项与表头从第 2 列开始一一对应；
//   - 标准 Flux 表头的第 1 列是空占位列（result/table 前的那个逗号），它不进入结果；
//   - result/table 只是 Flux 的注解列，若位于数据列最前面则过滤掉；真实数据列全部保留；
//   - 运行时错误表（error/reference，无 result/table）会被识别为查询错误；
//   - 空值（含 #default 补齐后仍为空）记为 nil，数字/布尔按 datatype 转换，dateTime 保留字符串。
func parseAnnotatedCSV(body []byte) ([]string, []Record, error) {
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	columns := make([]string, 0, 8)
	rows := make([]Record, 0, 16)
	seenColumns := make(map[string]struct{})

	reader := csv.NewReader(bytes.NewReader(body))
	// Flux 不同表的列数不同，交由解析器自行校验；个别字段允许宽松处理。
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true

	var (
		datatypes     []string
		defaults      []string
		header        []string
		table         *csvTable
		expectHeader  bool
		errorMessages []string
	)

	for {
		rec, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("invalid annotated CSV: %w", err)
		}
		if len(rec) == 0 || allEmpty(rec) {
			continue
		}

		// 只把已知的 # 注解头当作控制行；其他以 "#" 开头的字段仍按普通数据行处理，
		// 避免某个字符串值恰好以 "#" 开头时被误吞。
		switch strings.ToLower(strings.TrimSpace(rec[0])) {
		case "#datatype":
			datatypes = append([]string(nil), rec[1:]...)
			defaults = nil
			header = nil
			expectHeader = true
			continue
		case "#default":
			defaults = append([]string(nil), rec[1:]...)
			expectHeader = true
			continue
		case "#group":
			expectHeader = true
			continue
		case "#warning":
			// Flux 的警告注释行不影响数据解析。
			continue
		case "#error":
			msg := strings.TrimSpace(strings.Join(rec[1:], " "))
			if msg == "" {
				msg = "influxdb returned an error"
			}
			return nil, nil, errors.New(msg)
		}

		// 没有新注解时，重复出现的同一表头（如空行分隔后再次给出 header）直接跳过。
		if !expectHeader && table != nil && len(rec) == len(header) && equalStrings(rec, header) {
			continue
		}
		if expectHeader || table == nil || looksLikeTableHeader(rec) {
			header = append([]string(nil), rec...)
			offset := 0
			if len(header) > 0 && header[0] == "" {
				offset = 1
			}
			table = &csvTable{}
			for i := offset; i < len(header); i++ {
				if header[i] == "" {
					continue
				}
				dt, dv := annotationAt(i, offset, datatypes, defaults)
				table.fields = append(table.fields, csvField{
					name:       header[i],
					rawIndex:   i,
					datatype:   dt,
					defaultVal: dv,
				})
			}
			// 标准 Flux 表把 result/table 放在最前面，它们只是注解列。
			if len(table.fields) >= 2 && table.fields[0].name == "result" && table.fields[1].name == "table" {
				table.fields = table.fields[2:]
			} else if len(table.fields) >= 2 && table.fields[0].name == "error" && table.fields[1].name == "reference" {
				// Flux 运行时错误表的表头是 ",error,reference"；两列同时存在时才判定，
				// 避免恰好有名为 error 的普通数据列被误判为查询失败。
				table.isError = true
			}
			if !table.isError {
				for _, f := range table.fields {
					if _, ok := seenColumns[f.name]; ok {
						continue
					}
					seenColumns[f.name] = struct{}{}
					columns = append(columns, f.name)
				}
			}
			expectHeader = false
			continue
		}

		if table.isError {
			msg := ""
			for _, f := range table.fields {
				v := fieldAt(rec, f.rawIndex)
				if f.name == "error" && strings.TrimSpace(v) != "" {
					msg = strings.TrimSpace(v)
				}
			}
			if msg == "" {
				// 某些版本可能把错误放在 reference 或其他列；取首个非空单元格兜底。
				for _, f := range table.fields {
					if v := strings.TrimSpace(fieldAt(rec, f.rawIndex)); v != "" {
						msg = v
						break
					}
				}
			}
			if msg != "" {
				errorMessages = append(errorMessages, msg)
			}
			continue
		}

		row := make(Record, len(table.fields))
		for _, f := range table.fields {
			raw := fieldAt(rec, f.rawIndex)
			if raw == "" && f.defaultVal != "" {
				raw = f.defaultVal
			}
			row[f.name] = convertCSVValue(raw, f.datatype)
		}
		rows = append(rows, row)
		if len(rows) > influxMaxQueryRows {
			return nil, nil, fmt.Errorf("too many rows (limit %d)", influxMaxQueryRows)
		}
	}

	if len(errorMessages) > 0 {
		return nil, nil, errors.New(strings.Join(errorMessages, "; "))
	}

	// 多表并集：每行缺失的列显式补 nil（序列化为 null）。
	for _, row := range rows {
		for _, col := range columns {
			if _, ok := row[col]; !ok {
				row[col] = nil
			}
		}
	}
	return columns, rows, nil
}

// annotationAt 从注解切片里取原始列下标对应的 datatype 与 default。
//
// 标准 annotated CSV 的 #datatype 行形如 "#datatype,string,long,string"，其值从
// rec[1:] 开始；表头 ",result,table,_value" 的 rawIndex=1 对应 datatypes[0]。
// 所以 offset 是表头前是否有一个空占位列（0 或 1）。
func annotationAt(rawIndex, offset int, datatypes, defaults []string) (string, string) {
	j := rawIndex - offset
	if j < 0 {
		return "", ""
	}
	var dt, dv string
	if j < len(datatypes) {
		dt = strings.TrimSpace(datatypes[j])
	}
	if j < len(defaults) {
		dv = defaults[j]
	}
	return dt, dv
}

// looksLikeTableHeader 判断一条没有紧邻注解的记录是否像 Flux 表头。
// 仅在缺少注解块时用于重新同步，不影响普通数据行。
func looksLikeTableHeader(rec []string) bool {
	if len(rec) >= 3 && rec[0] == "" {
		if rec[1] == "result" && rec[2] == "table" {
			return true
		}
		if rec[1] == "error" && rec[2] == "reference" {
			return true
		}
	}
	if len(rec) >= 2 && rec[0] == "result" && rec[1] == "table" {
		return true
	}
	return false
}

func allEmpty(rec []string) bool {
	for _, s := range rec {
		if s != "" {
			return false
		}
	}
	return true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func fieldAt(rec []string, idx int) string {
	if idx < 0 || idx >= len(rec) {
		return ""
	}
	return rec[idx]
}

// convertCSVValue 按 annotated CSV 的 datatype 把原始字符串转成 JSON 可编码的值。
// 空字符串代表 null；无法解析的非空值退回原始字符串，避免一条脏数据毁掉整个查询结果。
func convertCSVValue(raw, datatype string) any {
	if raw == "" {
		return nil
	}
	dt := strings.ToLower(strings.TrimSpace(datatype))
	switch {
	case dt == "long" || dt == "int64" || dt == "integer" ||
		dt == "unsignedlong" || dt == "uint64" || dt == "uint":
		// 64 位整数超出 JavaScript 的安全整数范围，按字符串交给前端，避免 JSON 数字精度丢失。
		return strings.TrimSpace(raw)
	case dt == "double" || dt == "float64":
		if f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	case dt == "boolean" || dt == "bool":
		if b, err := strconv.ParseBool(strings.TrimSpace(raw)); err == nil {
			return b
		}
	case dt == "string" || strings.HasPrefix(dt, "datetime") || dt == "duration" || dt == "base64binary":
		return raw
	}
	return raw
}
