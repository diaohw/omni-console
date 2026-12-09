# -*- coding: utf-8 -*-
"""PG 采集扩展：表注释、列自增/生成列、索引类型/条件、外键行为、CHECK NOT VALID。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\postgres.go"
s = io.open(P, encoding="utf-8").read()

# ---------------- Tables：表注释 ----------------
OLD_T = '''	query := "SELECT table_schema, table_name, table_type FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')"
	if schema != "" {
		query += " AND table_schema = '" + schema + "'"
	}
	query += " ORDER BY table_name"'''
NEW_T = '''	query := `SELECT t.table_schema, t.table_name, t.table_type,
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM information_schema.tables t
JOIN pg_class c ON c.relname = t.table_name
JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = t.table_schema
WHERE t.table_schema NOT IN ('pg_catalog','information_schema')`
	if schema != "" {
		query += " AND t.table_schema = '" + schema + "'"
	}
	query += " ORDER BY t.table_name"'''
assert OLD_T in s, "Tables 未匹配"
s = s.replace(OLD_T, NEW_T, 1)

s = s.replace(
    """		var sch, name, typ string
		if err := rows.Scan(&sch, &name, &typ); err != nil {
			return nil, err
		}""",
    """		var sch, name, typ, comment string
		if err := rows.Scan(&sch, &name, &typ, &comment); err != nil {
			return nil, err
		}""",
    1,
)
s = s.replace(
    "		out = append(out, TableMeta{Schema: sch, Name: name, Type: kind})",
    "		out = append(out, TableMeta{Schema: sch, Name: name, Type: kind, Comment: comment})",
    1,
)

# ---------------- Columns：自增 / 生成列 ----------------
OLD_C = '''       CASE
           WHEN c.data_type IN ('numeric', 'decimal') THEN COALESCE(c.numeric_scale, 0)
           ELSE 0
       END,'''
NEW_C = '''       CASE
           WHEN c.data_type IN ('numeric', 'decimal') THEN COALESCE(c.numeric_scale, 0)
           ELSE 0
       END,
       (c.is_identity = 'YES' OR COALESCE(c.column_default, '') LIKE 'nextval%'),
       COALESCE(c.generation_expression, ''),'''
assert OLD_C in s, "Columns 列未匹配"
s = s.replace(OLD_C, NEW_C, 1)

s = s.replace(
    """		var name, typ, nullable, def, comment sql.NullString
		var length, scale int
		var isPK bool
		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale, &isPK, &comment); err != nil {
			return nil, err
		}""",
    """		var name, typ, nullable, def, comment, generated sql.NullString
		var length, scale int
		var isPK, autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale,
			&isPK, &comment, &autoInc, &generated); err != nil {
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

# ---------------- Indexes：类型 / 条件 / 原始定义 ----------------
OLD_I = '''	const query = `
SELECT c.relname,
       pg_get_indexdef(ix.indexrelid),
       ix.indisprimary
FROM pg_index ix
JOIN pg_class c ON c.oid = ix.indexrelid
JOIN pg_class t ON t.oid = ix.indrelid
JOIN pg_namespace n ON n.oid = t.relnamespace
WHERE t.relname = $1 AND n.nspname = $2
ORDER BY ix.indisprimary DESC, c.relname`'''
NEW_I = '''	const query = `
SELECT c.relname,
       pg_get_indexdef(ix.indexrelid),
       ix.indisprimary,
       COALESCE(am.amname, ''),
       COALESCE(pg_get_expr(ix.indpred, ix.indrelid), '')
FROM pg_index ix
JOIN pg_class c ON c.oid = ix.indexrelid
JOIN pg_class t ON t.oid = ix.indrelid
JOIN pg_namespace n ON n.oid = t.relnamespace
LEFT JOIN pg_am am ON am.oid = c.relam
WHERE t.relname = $1 AND n.nspname = $2
ORDER BY ix.indisprimary DESC, c.relname`'''
assert OLD_I in s, "Indexes 未匹配"
s = s.replace(OLD_I, NEW_I, 1)

s = s.replace(
    """		var name, def string
		var primary bool
		if err := rows.Scan(&name, &def, &primary); err != nil {
			return nil, err
		}""",
    """		var name, def, method, where string
		var primary bool
		if err := rows.Scan(&name, &def, &primary, &method, &where); err != nil {
			return nil, err
		}""",
    1,
)
s = s.replace(
    """			Unique:  primary || strings.Contains(def, "UNIQUE"),
			Primary: primary,
		})""",
    """			Unique:  primary || strings.Contains(def, "UNIQUE"),
			Primary: primary,
			Method:  method,
			Where:   where,
			RawDef:  def,
		})""",
    1,
)

# ---------------- ForeignKeys：级联行为 ----------------
OLD_F = '''SELECT con.conname,
       att.attname,
       ref.relname,
       refatt.attname
FROM pg_constraint con'''
NEW_F = '''SELECT con.conname,
       att.attname,
       ref.relname,
       refatt.attname,
       con.confdeltype::text,
       con.confupdtype::text
FROM pg_constraint con'''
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
			OnDelete: FKActionPG(delRule), OnUpdate: FKActionPG(updRule),
		})""",
    1,
)

# ---------------- Checks：NOT VALID ----------------
s = s.replace(
    """SELECT con.conname, pg_get_constraintdef(con.oid)
FROM pg_constraint con""",
    """SELECT con.conname, pg_get_constraintdef(con.oid), NOT con.convalidated
FROM pg_constraint con""",
    1,
)
s = s.replace(
    """		var c CheckMeta
		if err := rows.Scan(&c.Name, &c.Expression); err != nil {
			return nil, err
		}""",
    """		var c CheckMeta
		if err := rows.Scan(&c.Name, &c.Expression, &c.NotValid); err != nil {
			return nil, err
		}""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
