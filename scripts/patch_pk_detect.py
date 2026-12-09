# -*- coding: utf-8 -*-
"""MySQL 主键判断改用 statistics.index_name='PRIMARY'（column_key 会把唯一非空索引误报为 PRI）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """       (COALESCE(extra, '') LIKE '%auto_increment%'),
       COALESCE(generation_expression, ''),
       COALESCE(column_type, ''),
       COALESCE(collation_name, ''),
       COALESCE(character_set_name, ''),
       COALESCE(extra, '')
FROM information_schema.columns WHERE table_name = ?`""",
    """       (COALESCE(extra, '') LIKE '%auto_increment%'),
       COALESCE(generation_expression, ''),
       COALESCE(column_type, ''),
       COALESCE(collation_name, ''),
       COALESCE(character_set_name, ''),
       COALESCE(extra, ''),
       EXISTS (
           SELECT 1 FROM information_schema.statistics s
           WHERE s.table_schema = c.table_schema
             AND s.table_name = c.table_name
             AND s.index_name = 'PRIMARY'
             AND s.column_name = c.column_name
       )
FROM information_schema.columns c WHERE c.table_name = ?`""",
    1,
)

# 表名/库名条件也要带别名
s = s.replace(
    '''		query += " AND table_schema = ?"
		args = append(args, schema)
	} else {
		query += " AND table_schema = DATABASE()"
	}
	query += " ORDER BY ordinal_position"

	rows, err := db.QueryContext(ctx, query, args...)''',
    '''		query += " AND c.table_schema = ?"
		args = append(args, schema)
	} else {
		query += " AND c.table_schema = DATABASE()"
	}
	query += " ORDER BY c.ordinal_position"

	rows, err := db.QueryContext(ctx, query, args...)''',
    1,
)

s = s.replace(
    """		var rawType, collation, charset, extra sql.NullString
		var length, scale int
		var autoInc bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &charset, &extra); err != nil {""",
    """		var rawType, collation, charset, extra sql.NullString
		var length, scale int
		var autoInc, isPK bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &charset, &extra,
			&isPK); err != nil {""",
    1,
)
s = s.replace(
    """			PrimaryKey: key.String == "PRI",""",
    """			PrimaryKey: isPK,""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
