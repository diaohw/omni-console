# -*- coding: utf-8 -*-
"""MySQL 采集扩展：引擎/字符集/排序、自增/生成列、索引类型、外键行为。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s = io.open(P, encoding="utf-8").read()

# ---------------- Tables ----------------
OLD_T = '''	query := "SELECT table_name, table_rows, table_comment FROM information_schema.tables WHERE table_type = 'BASE TABLE'"'''
NEW_T = '''	query := `SELECT table_name, table_rows, table_comment,
       COALESCE(engine, ''), COALESCE(table_collation, ''),
       COALESCE(SUBSTRING_INDEX(table_collation, '_', 1), '')
FROM information_schema.tables WHERE table_type = 'BASE TABLE'`'''
assert OLD_T in s, "Tables 未匹配"
s = s.replace(OLD_T, NEW_T, 1)

s = s.replace(
    """		var name, comment string
		var tableRows int64
		if err := rows.Scan(&name, &tableRows, &comment); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{Schema: schema, Name: name, Type: "table", Comment: comment, Rows: tableRows})""",
    """		var name, comment, engine, collation, charset string
		var tableRows int64
		if err := rows.Scan(&name, &tableRows, &comment, &engine, &collation, &charset); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{
			Schema: schema, Name: name, Type: "table", Comment: comment, Rows: tableRows,
			Engine: engine, Charset: charset, Collation: collation,
		})""",
    1,
)

# ---------------- Columns ----------------
OLD_C = '''       CASE
           WHEN data_type IN ('decimal', 'numeric') THEN COALESCE(numeric_scale, 0)
           ELSE 0
       END'''
NEW_C = '''       CASE
           WHEN data_type IN ('decimal', 'numeric') THEN COALESCE(numeric_scale, 0)
           ELSE 0
       END,
       (COALESCE(extra, '') LIKE '%auto_increment%'),
       COALESCE(generation_expression, '')'''
assert OLD_C in s, "Columns 列未匹配"
s = s.replace(OLD_C, NEW_C, 1)

s = s.replace(
    """		var name, typ, nullable, key, def, comment sql.NullString
		var length, scale int
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment, &length, &scale); err != nil {
			return nil, err
		}""",
    """		var name, typ, nullable, key, def, comment, generated sql.NullString
		var length, scale int
		var autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated); err != nil {
			return nil, err
		}""",
    1,
)
s = s.replace(
    """			Comment:    comment.String,
			Length:     length,
			Scale:      scale,
		})""",
    """			Comment:       comment.String,
			Length:        length,
			Scale:         scale,
			AutoIncrement: autoInc,
			Generated:     generated.String,
		})""",
    1,
)

# ---------------- Indexes ----------------
OLD_I = '''	query := "SELECT index_name, column_name, non_unique FROM information_schema.statistics WHERE table_name = '" + table + "'"'''
NEW_I = '''	query := "SELECT index_name, column_name, non_unique, index_type FROM information_schema.statistics WHERE table_name = '" + table + "'"'''
assert OLD_I in s, "Indexes 未匹配"
s = s.replace(OLD_I, NEW_I, 1)

s = s.replace(
    """		var name, column string
		var nonUnique int
		if err := rows.Scan(&name, &column, &nonUnique); err != nil {
			return nil, err
		}""",
    """		var name, column, method string
		var nonUnique int
		if err := rows.Scan(&name, &column, &nonUnique, &method); err != nil {
			return nil, err
		}""",
    1,
)
s = s.replace(
    """			idx = &IndexMeta{
				Name:    name,
				Unique:  nonUnique == 0,
				Primary: name == "PRIMARY",
			}""",
    """			idx = &IndexMeta{
				Name:    name,
				Unique:  nonUnique == 0,
				Primary: name == "PRIMARY",
				Method:  method,
			}""",
    1,
)

# ---------------- ForeignKeys ----------------
OLD_F = '''	query := "SELECT constraint_name, column_name, referenced_table_name, referenced_column_name FROM information_schema.key_column_usage WHERE table_name = '" + table + "' AND referenced_table_name IS NOT NULL"'''
NEW_F = '''	query := `SELECT k.constraint_name, k.column_name, k.referenced_table_name, k.referenced_column_name,
       COALESCE(r.delete_rule, ''), COALESCE(r.update_rule, '')
FROM information_schema.key_column_usage k
LEFT JOIN information_schema.referential_constraints r
       ON r.constraint_name = k.constraint_name AND r.constraint_schema = k.table_schema
WHERE k.table_name = '` + table + `' AND k.referenced_table_name IS NOT NULL`'''
assert OLD_F in s, "ForeignKeys 未匹配"
s = s.replace(OLD_F, NEW_F, 1)

s = s.replace(
    """		var name, col, refTable, refCol string
		if err := rows.Scan(&name, &col, &refTable, &refCol); err != nil {
			return nil, err
		}
		out = append(out, ForeignKeyMeta{Name: name, Column: col, RefTable: refTable, RefColumn: refCol})""",
    """		var name, col, refTable, refCol, delRule, updRule string
		if err := rows.Scan(&name, &col, &refTable, &refCol, &delRule, &updRule); err != nil {
			return nil, err
		}
		out = append(out, ForeignKeyMeta{
			Name: name, Column: col, RefTable: refTable, RefColumn: refCol,
			OnDelete: normFK(delRule), OnUpdate: normFK(updRule),
		})""",
    1,
)

s = s.rstrip() + '''

// normFK 归一化外键动作（MySQL 原样是 "NO ACTION" / "CASCADE" / "SET NULL"）。
func normFK(v string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "CASCADE", "RESTRICT", "SET NULL", "SET DEFAULT":
		return strings.ToUpper(strings.TrimSpace(v))
	default:
		return ""
	}
}
'''
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
