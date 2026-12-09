# -*- coding: utf-8 -*-
"""补齐采集：RawType/Collation/OnUpdate、索引前缀/表达式、表 RowFormat/AutoIncrement。"""
import io

# ================= dialect.go =================
P1 = r"E:\Workspace\omni-console\engine\internal\dialect\dialect.go"
s1 = io.open(P1, encoding="utf-8").read()

s1 = s1.replace(
    """	// Collation 排序规则
	Collation string `json:"collation,omitempty"`
}""",
    """	// Collation 排序规则
	Collation string `json:"collation,omitempty"`
	// RowFormat 行格式（MySQL：DYNAMIC / COMPACT / REDUNDANT）
	RowFormat string `json:"rowFormat,omitempty"`
	// AutoIncrement 自增当前值（MySQL）
	AutoIncrement int64 `json:"autoIncrement,omitempty"`
}""",
    1,
)

s1 = s1.replace(
    """	// Generated 生成列表达式（GENERATED ALWAYS AS ...）
	Generated string `json:"generated,omitempty"`
}""",
    """	// Generated 生成列表达式（GENERATED ALWAYS AS ...）
	Generated string `json:"generated,omitempty"`
	// RawType 原始列类型（MySQL column_type，含 unsigned / zerofill / 显示宽度）
	RawType string `json:"rawType,omitempty"`
	// Collation 列级排序规则（与表级不同时才有意义）
	Collation string `json:"collation,omitempty"`
	// OnUpdate 自动更新表达式（MySQL：CURRENT_TIMESTAMP）
	OnUpdate string `json:"onUpdate,omitempty"`
}""",
    1,
)

s1 = s1.replace(
    """	// RawDef 原始索引定义（PG：pg_get_indexdef，含表达式/排序/WHERE，保真）
	RawDef string `json:"rawDef,omitempty"`
}""",
    """	// RawDef 原始索引定义（PG：pg_get_indexdef，含表达式/排序/WHERE，保真）
	RawDef string `json:"rawDef,omitempty"`
	// SubParts 前缀索引长度（MySQL sub_part；0 表示整列）
	SubParts []int `json:"subParts,omitempty"`
	// Expressions 表达式索引的表达式（MySQL 8.0.13+）
	Expressions []string `json:"expressions,omitempty"`
}""",
    1,
)

io.open(P1, "w", encoding="utf-8").write(s1)

# ================= mysql.go =================
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s2 = io.open(P2, encoding="utf-8").read()

# ---- Tables ----
s2 = s2.replace(
    """	query := `SELECT table_name, table_rows, table_comment,
       COALESCE(engine, ''), COALESCE(table_collation, ''),
       COALESCE(SUBSTRING_INDEX(table_collation, '_', 1), '')
FROM information_schema.tables WHERE table_type = 'BASE TABLE'`""",
    """	query := `SELECT table_name, table_rows, table_comment,
       COALESCE(engine, ''), COALESCE(table_collation, ''),
       COALESCE(SUBSTRING_INDEX(table_collation, '_', 1), ''),
       COALESCE(row_format, ''), COALESCE(auto_increment, 0)
FROM information_schema.tables WHERE table_type = 'BASE TABLE'`""",
    1,
)
s2 = s2.replace(
    """		var name, comment, engine, collation, charset string
		var tableRows int64
		if err := rows.Scan(&name, &tableRows, &comment, &engine, &collation, &charset); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{
			Schema: schema, Name: name, Type: "table", Comment: comment, Rows: tableRows,
			Engine: engine, Charset: charset, Collation: collation,
		})""",
    """		var name, comment, engine, collation, charset, rowFormat string
		var tableRows, autoInc int64
		if err := rows.Scan(&name, &tableRows, &comment, &engine, &collation, &charset,
			&rowFormat, &autoInc); err != nil {
			return nil, err
		}
		out = append(out, TableMeta{
			Schema: schema, Name: name, Type: "table", Comment: comment, Rows: tableRows,
			Engine: engine, Charset: charset, Collation: collation,
			RowFormat: rowFormat, AutoIncrement: autoInc,
		})""",
    1,
)

# ---- Columns ----
s2 = s2.replace(
    """       (COALESCE(extra, '') LIKE '%auto_increment%'),
       COALESCE(generation_expression, '')
FROM information_schema.columns WHERE table_name = ?`""",
    """       (COALESCE(extra, '') LIKE '%auto_increment%'),
       COALESCE(generation_expression, ''),
       COALESCE(column_type, ''),
       COALESCE(collation_name, ''),
       COALESCE(extra, '')
FROM information_schema.columns WHERE table_name = ?`""",
    1,
)
s2 = s2.replace(
    """		var name, typ, nullable, key, def, comment, generated sql.NullString
		var length, scale int
		var autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated); err != nil {
			return nil, err
		}""",
    """		var name, typ, nullable, key, def, comment, generated sql.NullString
		var rawType, collation, extra sql.NullString
		var length, scale int
		var autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &extra); err != nil {
			return nil, err
		}""",
    1,
)
s2 = s2.replace(
    """			AutoIncrement: autoInc,
			Generated:     generated.String,
		})""",
    """			AutoIncrement: autoInc,
			Generated:     generated.String,
			RawType:       rawType.String,
			Collation:     collation.String,
			OnUpdate:      extractOnUpdate(extra.String),
		})""",
    1,
)

# ---- Indexes ----
s2 = s2.replace(
    """	query := "SELECT index_name, column_name, non_unique, index_type FROM information_schema.statistics WHERE table_name = '" + table + "'"
	if schema != "" {
		query += " AND table_schema = '" + schema + "'"
	} else {
		query += " AND table_schema = DATABASE()"
	}
	query += " ORDER BY index_name, seq_in_index"
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}""",
    """	build := func(withExpr bool) string {
		exprCol := "''"
		if withExpr {
			exprCol = "COALESCE(expression, '')"
		}
		q := "SELECT index_name, column_name, non_unique, index_type, COALESCE(sub_part, 0), " +
			exprCol + " FROM information_schema.statistics WHERE table_name = '" + table + "'"
		if schema != "" {
			q += " AND table_schema = '" + schema + "'"
		} else {
			q += " AND table_schema = DATABASE()"
		}
		return q + " ORDER BY index_name, seq_in_index"
	}
	rows, err := db.QueryContext(ctx, build(true))
	if err != nil {
		// MySQL 8.0.13 以下没有 expression 列，回退
		rows, err = db.QueryContext(ctx, build(false))
		if err != nil {
			return nil, err
		}
	}""",
    1,
)
s2 = s2.replace(
    """		var name, column, method string
		var nonUnique int
		if err := rows.Scan(&name, &column, &nonUnique, &method); err != nil {
			return nil, err
		}""",
    """		var name, column, method, expr string
		var nonUnique, subPart int
		if err := rows.Scan(&name, &column, &nonUnique, &method, &subPart, &expr); err != nil {
			return nil, err
		}""",
    1,
)
s2 = s2.replace(
    """		idx.Columns = append(idx.Columns, column)
	}""",
    """		idx.Columns = append(idx.Columns, column)
		idx.SubParts = append(idx.SubParts, subPart)
		if expr != "" {
			idx.Expressions = append(idx.Expressions, expr)
		}
	}""",
    1,
)

# ---- 辅助 ----
s2 = s2.rstrip() + '''

// extractOnUpdate 从 EXTRA 里取出 "on update CURRENT_TIMESTAMP" 的表达式部分。
func extractOnUpdate(extra string) string {
	low := strings.ToLower(extra)
	const marker = "on update "
	i := strings.Index(low, marker)
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(extra[i+len(marker):])
}
'''
io.open(P2, "w", encoding="utf-8").write(s2)

# ================= postgres.go =================
P3 = r"E:\Workspace\omni-console\engine\internal\dialect\postgres.go"
s3 = io.open(P3, encoding="utf-8").read()

s3 = s3.replace(
    """       (c.is_identity = 'YES' OR COALESCE(c.column_default, '') LIKE 'nextval%'),
       COALESCE(c.generation_expression, ''),""",
    """       (c.is_identity = 'YES' OR COALESCE(c.column_default, '') LIKE 'nextval%'),
       COALESCE(c.generation_expression, ''),
       COALESCE(c.collation_name, ''),""",
    1,
)
s3 = s3.replace(
    """		var name, typ, nullable, def, comment, generated sql.NullString
		var length, scale int
		var isPK, autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale,
			&autoInc, &generated, &isPK, &comment); err != nil {""",
    """		var name, typ, nullable, def, comment, generated, collation sql.NullString
		var length, scale int
		var isPK, autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &def, &length, &scale,
			&autoInc, &generated, &collation, &isPK, &comment); err != nil {""",
    1,
)
s3 = s3.replace(
    """			AutoIncrement: autoInc,
			Generated:     generated.String,
		})""",
    """			AutoIncrement: autoInc,
			Generated:     generated.String,
			Collation:     collation.String,
		})""",
    1,
)
io.open(P3, "w", encoding="utf-8").write(s3)

print("ok")
