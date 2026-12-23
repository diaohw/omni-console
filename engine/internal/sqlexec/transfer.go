package sqlexec

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// LiteralFor 把一行结果里的单个值渲染成当前方言的 SQL 字面量。
// 导出转储（转储 SQL 文件）与批量写入共用：时间串按库格式归一，
// 二进制走十六进制字面量，ClickHouse 的字符串按反斜杠转义规则处理。
func LiteralFor(typ conn.ConnType, v any) string {
	if b, ok := v.([]byte); ok {
		h := hex.EncodeToString(b)
		switch typ {
		case conn.TypeMySQL:
			return "X'" + h + "'"
		case conn.TypeClickHouse:
			return "unhex('" + h + "')"
		default:
			return "'\\x" + h + "'"
		}
	}
	// 结果集把时间列统一成带偏移的 RFC3339（2024-08-27T00:00:00+08:00）。
	// 若照 parseTimeLiteral 走 UTC，会写成 2024-08-26 16:00:00，
	// 用户看到的值和导入后的值就对不上了 —— 这里保留墙钟时间。
	if s, ok := v.(string); ok {
		if nt, ok := transferTimeText(s); ok {
			return "'" + nt + "'"
		}
	}
	// 数组（ClickHouse 的 Array(T)/嵌套）必须渲染成 [..]，不能落到 fmt.Sprint 的 "[a b]"
	if lit, ok := compositeLiteral(typ, v); ok {
		return lit
	}
	if typ == conn.TypeClickHouse {
		return literalForCH(v)
	}
	return literalFor(v)
}

// compositeLiteral 处理切片/数组/映射这类复合值，不支持时返回 false 交回普通分支。
func compositeLiteral(typ conn.ConnType, v any) (string, bool) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return "", false
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		parts := make([]string, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			parts[i] = LiteralFor(typ, rv.Index(i).Interface())
		}
		body := strings.Join(parts, ", ")
		if typ == conn.TypeClickHouse {
			return "[" + body + "]", true
		}
		return "'[" + strings.Join(parts, ", ") + "]'", true
	case reflect.Map:
		// ClickHouse 的 Map(K,V) 字面量写法：{'k': v, 'k2': v2}
		if typ == conn.TypeClickHouse {
			keys := rv.MapKeys()
			sort.Slice(keys, func(i, j int) bool {
				return fmt.Sprint(keys[i].Interface()) < fmt.Sprint(keys[j].Interface())
			})
			pairs := make([]string, 0, len(keys))
			for _, k := range keys {
				pairs = append(pairs, LiteralFor(typ, k.Interface())+": "+
					LiteralFor(typ, rv.MapIndex(k).Interface()))
			}
			return "{" + strings.Join(pairs, ", ") + "}", true
		}
		b, err := json.Marshal(v)
		if err != nil {
			return "", false
		}
		return literalFor(string(b)), true
	}
	return "", false
}

// transferTimeText 识别时间串并转成 "2006-01-02 15:04:05[.fff]"，保留原时区墙钟。
func transferTimeText(s string) (string, bool) {
	if len(s) < 19 || s[4] != '-' || s[7] != '-' {
		return "", false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		if t.Nanosecond() != 0 {
			return t.Format("2006-01-02 15:04:05.999999999"), true
		}
		return t.Format("2006-01-02 15:04:05"), true
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			if t.Nanosecond() != 0 {
				return t.Format("2006-01-02 15:04:05.999999999"), true
			}
			return t.Format("2006-01-02 15:04:05"), true
		}
	}
	return "", false
}

// buildInsertValues 把一批行拼成 `INSERT INTO t (c1, c2) VALUES (..), (..);`
func buildInsertValues(typ conn.ConnType, tableRef string, cols []string, rows [][]any) string {
	var b strings.Builder
	b.WriteString("INSERT INTO ")
	b.WriteString(tableRef)
	if len(cols) > 0 {
		b.WriteString(" (")
		b.WriteString(joinQuoted(typ, cols))
		b.WriteString(")")
	}
	b.WriteString(" VALUES\n")
	for i, row := range rows {
		b.WriteString("(")
		for j, v := range row {
			if j > 0 {
				b.WriteString(", ")
			}
			b.WriteString(LiteralFor(typ, v))
		}
		b.WriteString(")")
		if i < len(rows)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString(";")
	return b.String()
}

// InsertRowsBatch 按 chunk 分批执行多行 INSERT（导入向导的批量写入）。
// 返回成功行数、逐批错误（不中断，除非整批构建失败）。
func (e *Executor) InsertRowsBatch(
	ctx context.Context,
	cfg *conn.ConnConfig,
	schema, table string,
	cols []string,
	rows [][]any,
	chunk int,
) (int64, []string) {
	return e.InsertRowsBatchProgress(ctx, cfg, schema, table, cols, rows, chunk, nil)
}

// InsertRowsBatchProgress 同 InsertRowsBatch，额外在每个 chunk 落地后回调一次进度
// （done = 已写完的行数，total = 总行数），用于前端进度条。onProgress 可为 nil。
func (e *Executor) InsertRowsBatchProgress(
	ctx context.Context,
	cfg *conn.ConnConfig,
	schema, table string,
	cols []string,
	rows [][]any,
	chunk int,
	onProgress func(done, total int),
) (int64, []string) {
	if chunk <= 0 {
		chunk = 200
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return 0, []string{err.Error()}
	}
	ref := qualify(d, schema, table)

	var meta map[string]dialect.ColumnMeta
	if cfg.Type == conn.TypeClickHouse {
		meta = e.chColumnTypes(ctx, cfg, schema, table)
	}

	var ok int64
	var errs []string
	for start := 0; start < len(rows); start += chunk {
		end := start + chunk
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]
		if meta != nil {
			norm := make([][]any, len(batch))
			for i, row := range batch {
				cp := make([]any, len(row))
				copy(cp, row)
				for j, c := range cols {
					if j < len(cp) {
						cp[j] = chNormalizeTimeValue(meta, c, cp[j])
					}
				}
				norm[i] = cp
			}
			batch = norm
		}
		stmt := buildInsertValues(cfg.Type, ref, cols, batch)
		if _, err := e.Exec(ctx, cfg, stmt); err != nil {
			errs = append(errs, fmt.Sprintf("第 %d-%d 行：%v", start+1, end, err))
			if onProgress != nil {
				onProgress(end, len(rows))
			}
			continue
		}
		ok += int64(len(batch))
		if onProgress != nil {
			onProgress(end, len(rows))
		}
	}
	return ok, errs
}
