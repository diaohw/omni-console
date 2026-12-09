# -*- coding: utf-8 -*-
"""1) Columns 查询只对「支持长度」的类型返回 length/scale；
2) typeExpr 加白名单，防止把整数位宽拼成 smallint(16)。"""
import io

# ---------------- PG Columns ----------------
P1 = r"E:\Workspace\omni-console\engine\internal\dialect\postgres.go"
s1 = io.open(P1, encoding="utf-8").read()

OLD_PG = """       COALESCE(c.character_maximum_length, c.numeric_precision, c.datetime_precision, 0),
       COALESCE(c.numeric_scale, 0),"""
NEW_PG = """       -- 只有「支持长度」的类型才取长度：
       -- 字符用 character_maximum_length；decimal/numeric 用 precision；
       -- 时间用 datetime_precision（timestamp(6) 合法）。
       -- 整数的 numeric_precision 是位宽（smallint=16），不能当长度用。
       CASE
           WHEN c.character_maximum_length IS NOT NULL THEN c.character_maximum_length
           WHEN c.data_type IN ('numeric', 'decimal') THEN COALESCE(c.numeric_precision, 0)
           WHEN c.data_type LIKE 'time%' OR c.data_type LIKE 'timestamp%'
                THEN COALESCE(c.datetime_precision, 0)
           ELSE 0
       END,
       CASE
           WHEN c.data_type IN ('numeric', 'decimal') THEN COALESCE(c.numeric_scale, 0)
           ELSE 0
       END,"""
assert OLD_PG in s1, "PG Columns 未匹配"
s1 = s1.replace(OLD_PG, NEW_PG, 1)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------------- MySQL Columns ----------------
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s2 = io.open(P2, encoding="utf-8").read()

OLD_MY = """       COALESCE(character_maximum_length, numeric_precision, datetime_precision, 0),
       COALESCE(numeric_scale, 0)"""
NEW_MY = """       CASE
           WHEN character_maximum_length IS NOT NULL THEN character_maximum_length
           WHEN data_type IN ('decimal', 'numeric') THEN COALESCE(numeric_precision, 0)
           WHEN data_type IN ('time', 'datetime', 'timestamp') THEN COALESCE(datetime_precision, 0)
           ELSE 0
       END,
       CASE
           WHEN data_type IN ('decimal', 'numeric') THEN COALESCE(numeric_scale, 0)
           ELSE 0
       END"""
assert OLD_MY in s2, "MySQL Columns 未匹配"
s2 = s2.replace(OLD_MY, NEW_MY, 1)
io.open(P2, "w", encoding="utf-8").write(s2)

# ---------------- typeExpr 白名单 ----------------
P3 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s3 = io.open(P3, encoding="utf-8").read()

OLD_TE = '''func typeExpr(c ColumnChange) string {
	s := strings.ToLower(strings.TrimSpace(c.Type))
	if c.Length > 0 {
		if c.Scale > 0 {
			s += fmt.Sprintf("(%d,%d)", c.Length, c.Scale)
		} else {
			s += fmt.Sprintf("(%d)", c.Length)
		}
	}
	return s
}'''
NEW_TE = '''// lengthTypes 支持 (n) / (n,m) 的类型；整数、布尔、文本等的长度位宽不可拼接。
var lengthTypes = map[string]bool{
	"varchar": true, "char": true, "nvarchar": true, "nchar": true,
	"character varying": true, "character": true, "varchar2": true,
	"decimal": true, "numeric": true, "dec": true,
	"time": true, "timestamp": true, "datetime": true, "timestamptz": true,
	"bit": true, "varbit": true, "binary": true, "varbinary": true,
}

// scaleTypes 支持 (n,m) 的类型。
var scaleTypes = map[string]bool{"decimal": true, "numeric": true, "dec": true}

func typeExpr(c ColumnChange) string {
	s := strings.ToLower(strings.TrimSpace(c.Type))
	if c.Length > 0 && lengthTypes[s] {
		if c.Scale > 0 && scaleTypes[s] {
			return fmt.Sprintf("%s(%d,%d)", s, c.Length, c.Scale)
		}
		return fmt.Sprintf("%s(%d)", s, c.Length)
	}
	return s
}'''
assert OLD_TE in s3, "typeExpr 未匹配"
s3 = s3.replace(OLD_TE, NEW_TE, 1)
io.open(P3, "w", encoding="utf-8").write(s3)

print("ok")
