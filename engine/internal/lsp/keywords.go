package lsp

import "strings"

// keywords 关键字超集，MySQL / PostgreSQL / 达梦共用；方言专属的关键字合并进同一份，
// 放在语法错误的提示里比缺项更不容易误导人。
var keywords = []string{
	"SELECT", "FROM", "WHERE", "INSERT", "INTO", "UPDATE", "SET", "DELETE", "VALUES",
	"JOIN", "LEFT", "RIGHT", "INNER", "OUTER", "FULL", "CROSS", "ON", "USING",
	"GROUP", "BY", "ORDER", "HAVING", "LIMIT", "OFFSET", "FETCH", "NEXT", "ROWS", "ONLY",
	"AND", "OR", "NOT", "IN", "LIKE", "ILIKE", "BETWEEN", "IS", "NULL", "EXISTS",
	"AS", "DISTINCT", "ALL", "UNION", "INTERSECT", "EXCEPT", "CASE", "WHEN", "THEN", "ELSE", "END",
	"WITH", "RECURSIVE", "OVER", "PARTITION", "WINDOW", "RETURNING",
	"CREATE", "ALTER", "DROP", "TABLE", "INDEX", "VIEW", "SCHEMA", "DATABASE",
	"PRIMARY", "FOREIGN", "KEY", "REFERENCES", "UNIQUE", "CHECK", "DEFAULT", "CONSTRAINT",
	"ADD", "COLUMN", "MODIFY", "RENAME", "TRUNCATE", "CASCADE", "RESTRICT",
	"GRANT", "REVOKE", "TO", "PUBLIC", "BEGIN", "COMMIT", "ROLLBACK", "SAVEPOINT",
	"EXPLAIN", "ANALYZE", "VACUUM", "SHOW", "DESCRIBE", "USE", "IF", "TEMP", "TEMPORARY",
	"ASC", "DESC", "NULLS", "FIRST", "LAST", "CAST", "INTERVAL", "TRUE", "FALSE",
}

// sqlFunction 内置函数补全项。
type sqlFunction struct {
	name    string
	sign    string
	detail  string
	insert  string
	snippet bool
}

var functions = []sqlFunction{
	{"COUNT", "COUNT(expr)", "聚合 · 计数", "COUNT(${1:*})", true},
	{"SUM", "SUM(expr)", "聚合 · 求和", "SUM(${1:expr})", true},
	{"AVG", "AVG(expr)", "聚合 · 平均", "AVG(${1:expr})", true},
	{"MIN", "MIN(expr)", "聚合 · 最小", "MIN(${1:expr})", true},
	{"MAX", "MAX(expr)", "聚合 · 最大", "MAX(${1:expr})", true},
	{"COALESCE", "COALESCE(a, b, ...)", "返回第一个非 NULL", "COALESCE(${1:a}, ${2:b})", true},
	{"NULLIF", "NULLIF(a, b)", "相等时返回 NULL", "NULLIF(${1:a}, ${2:b})", true},
	{"CAST", "CAST(expr AS type)", "类型转换", "CAST(${1:expr} AS ${2:type})", true},
	{"CONCAT", "CONCAT(a, b, ...)", "字符串拼接", "CONCAT(${1:a}, ${2:b})", true},
	{"SUBSTRING", "SUBSTRING(str, start, len)", "截取子串", "SUBSTRING(${1:str}, ${2:1}, ${3:2})", true},
	{"TRIM", "TRIM(str)", "去首尾空格", "TRIM(${1:str})", true},
	{"UPPER", "UPPER(str)", "转大写", "UPPER(${1:str})", true},
	{"LOWER", "LOWER(str)", "转小写", "LOWER(${1:str})", true},
	{"LENGTH", "LENGTH(str)", "字符串长度", "LENGTH(${1:str})", true},
	{"REPLACE", "REPLACE(str, from, to)", "字符串替换", "REPLACE(${1:str}, ${2:from}, ${3:to})", true},
	{"ROUND", "ROUND(num, digits)", "四舍五入", "ROUND(${1:num}, ${2:2})", true},
	{"ABS", "ABS(num)", "绝对值", "ABS(${1:num})", true},
	{"CEIL", "CEIL(num)", "向上取整", "CEIL(${1:num})", true},
	{"FLOOR", "FLOOR(num)", "向下取整", "FLOOR(${1:num})", true},
	{"NOW", "NOW()", "当前时间（MySQL）", "NOW()", false},
	{"CURRENT_DATE", "CURRENT_DATE", "当前日期", "CURRENT_DATE", false},
	{"CURRENT_TIMESTAMP", "CURRENT_TIMESTAMP", "当前时间戳", "CURRENT_TIMESTAMP", false},
	{"DATE_FORMAT", "DATE_FORMAT(ts, fmt)", "时间格式化（MySQL）", "DATE_FORMAT(${1:ts}, '${2:%Y-%m-%d}')", true},
	{"DATE_TRUNC", "DATE_TRUNC(field, ts)", "时间截断（PG）", "DATE_TRUNC('${1:day}', ${2:ts})", true},
	{"EXTRACT", "EXTRACT(field FROM ts)", "取时间分量", "EXTRACT(${1:year} FROM ${2:ts})", true},
	{"TO_CHAR", "TO_CHAR(ts, fmt)", "时间转字符串（PG）", "TO_CHAR(${1:ts}, '${2:YYYY-MM-DD}')", true},
	{"ROW_NUMBER", "ROW_NUMBER() OVER (...)", "窗口序号", "ROW_NUMBER() OVER (PARTITION BY ${1:col} ORDER BY ${2:col})", true},
	{"RANK", "RANK() OVER (...)", "窗口排名", "RANK() OVER (ORDER BY ${1:col} DESC)", true},
	{"JSON_EXTRACT", "JSON_EXTRACT(doc, path)", "取 JSON 字段", "JSON_EXTRACT(${1:doc}, '${2:$.key}')", true},
	{"GENERATE_SERIES", "GENERATE_SERIES(a, b, step)", "生成序列（PG）", "GENERATE_SERIES(${1:1}, ${2:10})", true},
}

func keywordItems() []CompletionItem {
	items := make([]CompletionItem, 0, len(keywords))
	for _, k := range keywords {
		items = append(items, CompletionItem{
			Label:      k,
			Kind:       kindKeyword,
			InsertText: k,
			SortText:   "4_" + k,
		})
	}
	return items
}

func functionItems() []CompletionItem {
	items := make([]CompletionItem, 0, len(functions))
	for _, f := range functions {
		kind := kindFunction
		if f.snippet {
			kind = kindSnippet
		}
		item := CompletionItem{
			Label:         f.name,
			Kind:          kind,
			Detail:        f.sign + " · " + f.detail,
			InsertText:    f.insert,
			Documentation: f.detail,
			SortText:      "3_" + f.name,
		}
		if f.snippet {
			item.InsertTextFormat = insertTextFormatSnippet
		}
		items = append(items, item)
	}
	return items
}

func isKeyword(word string) bool {
	up := strings.ToUpper(word)
	for _, k := range keywords {
		if k == up {
			return true
		}
	}
	return false
}