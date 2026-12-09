# -*- coding: utf-8 -*-
"""补 normalizeDefault：字符串类默认值加引号，数值/函数类原样。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    "			Default:    nilIfEmpty(c.Default),",
    "			Default:    normalizeDefault(c.DataType, c.Default),",
    1,
)

s = s.replace(
    """func nilIfEmpty(s string) *string {""",
    """// numericTypes / timeTypes 用于判断默认值是否需要加引号。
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
//   - 其它：加单引号并转义（'RUNNING'、''）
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
	if len(plain) >= 2 && ((plain[0] == '\\'' && plain[len(plain)-1] == '\\'') ||
		(plain[0] == '"' && plain[len(plain)-1] == '"')) {
		plain = plain[1 : len(plain)-1]
	}
	quoted := "'" + strings.ReplaceAll(plain, "'", "''") + "'"
	return &quoted
}

func nilIfEmpty(s string) *string {""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
