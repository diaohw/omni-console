# -*- coding: utf-8 -*-
"""支持降序主键（MySQL 8 的 PRIMARY KEY (col DESC)）。"""
import io

# 1) ColumnMeta 加 PKDesc
P1 = r"E:\Workspace\omni-console\engine\internal\dialect\dialect.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    """	// OnUpdate 自动更新表达式（MySQL：CURRENT_TIMESTAMP）
	OnUpdate string `json:"onUpdate,omitempty"`""",
    """	// OnUpdate 自动更新表达式（MySQL：CURRENT_TIMESTAMP）
	OnUpdate string `json:"onUpdate,omitempty"`
	// PKDesc 主键列是否降序（MySQL 8：PRIMARY KEY (col DESC)）
	PKDesc bool `json:"pkDesc,omitempty"`""",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# 2) MySQL 采集：主键列的 statistics.collation = 'D'
P2 = r"E:\Workspace\omni-console\engine\internal\dialect\mysql.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    """       EXISTS (
           SELECT 1 FROM information_schema.statistics s
           WHERE s.table_schema = c.table_schema
             AND s.table_name = c.table_name
             AND s.index_name = 'PRIMARY'
             AND s.column_name = c.column_name
       )
FROM information_schema.columns c WHERE c.table_name = ?`""",
    """       EXISTS (
           SELECT 1 FROM information_schema.statistics s
           WHERE s.table_schema = c.table_schema
             AND s.table_name = c.table_name
             AND s.index_name = 'PRIMARY'
             AND s.column_name = c.column_name
       ),
       COALESCE((
           SELECT s.collation FROM information_schema.statistics s
           WHERE s.table_schema = c.table_schema
             AND s.table_name = c.table_name
             AND s.index_name = 'PRIMARY'
             AND s.column_name = c.column_name
       ), 'A')
FROM information_schema.columns c WHERE c.table_name = ?`""",
    1,
)
s2 = s2.replace(
    """		var autoInc, isPK bool
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &charset, &extra,
			&isPK); err != nil {""",
    """		var autoInc, isPK bool
		var pkOrder string
		if err := rows.Scan(&name, &typ, &nullable, &key, &def, &comment,
			&length, &scale, &autoInc, &generated, &rawType, &collation, &charset, &extra,
			&isPK, &pkOrder); err != nil {""",
    1,
)
s2 = s2.replace(
    """			PrimaryKey: isPK,""",
    """			PrimaryKey: isPK,
			PKDesc:     pkOrder == "D",""",
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)

# 3) ColumnChange 加 PKDesc，CREATE 主键拼 DESC
P3 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s3 = io.open(P3, encoding="utf-8").read()
s3 = s3.replace(
    """	// AutoIncrement 自增列（MySQL AUTO_INCREMENT / PG IDENTITY）
	AutoIncrement bool `json:"autoIncrement,omitempty"`""",
    """	// AutoIncrement 自增列（MySQL AUTO_INCREMENT / PG IDENTITY）
	AutoIncrement bool `json:"autoIncrement,omitempty"`
	// PKDesc 主键列降序
	PKDesc bool `json:"pkDesc,omitempty"`""",
    1,
)
s3 = s3.replace(
    """			if c.PrimaryKey {
				pks = append(pks, quote(typ, c.Name))
			}""",
    """			if c.PrimaryKey {
				col := quote(typ, c.Name)
				if c.PKDesc && isMySQL {
					col += " DESC"
				}
				pks = append(pks, col)
			}""",
    1,
)
io.open(P3, "w", encoding="utf-8").write(s3)

# 4) snapshot 传递
P4 = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s4 = io.open(P4, encoding="utf-8").read()
s4 = s4.replace(
    """			AutoIncrement: c.AutoIncrement,""",
    """			AutoIncrement: c.AutoIncrement,
			PKDesc:        c.PKDesc,""",
    1,
)
io.open(P4, "w", encoding="utf-8").write(s4)
print("ok")
