# -*- coding: utf-8 -*-
"""SnapshotTable 补表级选项（engine/charset/collation/rowFormat/comment）+ 列级字符集。"""
import io

# ---------- dialect.go：ColumnMeta 加 Charset ----------
P1 = r"E:\Workspace\omni-console\engine\internal\dialect\dialect.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    """	// Collation 列级排序规则（与表级不同时才有意义）
	Collation string `json:"collation,omitempty"`""",
    """	// Collation 列级排序规则（与表级不同时才有意义）
	Collation string `json:"collation,omitempty"`
	// Charset 列级字符集（MySQL character_set_name）
	Charset string `json:"charset,omitempty"`""",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- mysql.go：查 character_set_name ----------
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    """       COALESCE(column_type, ''),
       COALESCE(collation_name, ''),
       COALESCE(extra, '')""",
    """       COALESCE(column_type, ''),
       COALESCE(collation_name, ''),
       COALESCE(character_set_name, ''),
       COALESCE(extra, '')""",
    1,
)
s2 = s2.replace(
    """		var rawType, collation, extra sql.NullString
		var length, scale int
		var autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &extra); err != nil {""",
    """		var rawType, collation, charset, extra sql.NullString
		var length, scale int
		var autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &charset, &extra); err != nil {""",
    1,
)
s2 = s2.replace(
    """			Collation:     collation.String,
			OnUpdate:      extractOnUpdate(extra.String),""",
    """			Collation:     collation.String,
			Charset:       charset.String,
			OnUpdate:      extractOnUpdate(extra.String),""",
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)

# ---------- ddl.go：typeExpr 拼字符集 ----------
P3 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s3 = io.open(P3, encoding="utf-8").read()
s3 = s3.replace(
    """	// RawType 是数据库给出的完整类型定义（如 "int unsigned" / "varchar(20)"），优先使用
	if c.RawType != "" {
		out := c.RawType
		if c.Collation != "" {
			out += " COLLATE " + c.Collation
		}
		return out
	}""",
    """	// RawType 是数据库给出的完整类型定义（如 "int unsigned" / "varchar(20)"），优先使用
	if c.RawType != "" {
		out := c.RawType
		if c.Charset != "" {
			out += " CHARACTER SET " + c.Charset
		}
		if c.Collation != "" {
			out += " COLLATE " + c.Collation
		}
		return out
	}""",
    1,
)
s3 = s3.replace(
    """	// Collation 列级排序规则
	Collation string `json:"collation,omitempty"`""",
    """	// Collation 列级排序规则
	Collation string `json:"collation,omitempty"`
	// Charset 列级字符集
	Charset string `json:"charset,omitempty"`""",
    1,
)
io.open(P3, "w", encoding="utf-8").write(s3)

# ---------- snapshot.go：表级选项 + 列字符集 ----------
P4 = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s4 = io.open(P4, encoding="utf-8").read()

s4 = s4.replace(
    """	cols, err := e.Columns(ctx, cfg, schema, table)""",
    """	// 表级选项（引擎/字符集/行格式/表注释）：MySQL 重建时必须带上
	if tables, terr := e.Tables(ctx, cfg, schema); terr == nil {
		for _, t := range tables {
			if t.Name != table {
				continue
			}
			def.Engine = t.Engine
			def.Charset = t.Charset
			def.Collation = t.Collation
			def.RowFormat = t.RowFormat
			def.Comment = t.Comment
			break
		}
	}

	cols, err := e.Columns(ctx, cfg, schema, table)""",
    1,
)
s4 = s4.replace(
    """			RawType:    c.RawType,
			Collation:  c.Collation,
			OnUpdate:   c.OnUpdate,""",
    """			RawType:    c.RawType,
			Collation:  c.Collation,
			Charset:    c.Charset,
			OnUpdate:   c.OnUpdate,""",
    1,
)
io.open(P4, "w", encoding="utf-8").write(s4)

print("ok")
