# -*- coding: utf-8 -*-
"""ddl.go: 支持 Create 模式（生成 CREATE TABLE）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

# 1) ColumnSpec 加 PrimaryKey
s = s.replace(
    '\tNullable bool    `json:"nullable"`',
    '\tNullable   bool `json:"nullable"`\n\tPrimaryKey bool `json:"primaryKey"`',
)

# 2) TableAlterReq 加 Create
s = s.replace(
    '\tSchema  string `json:"schema"`\n\tTable   string `json:"table"`',
    '\tSchema  string `json:"schema"`\n\tTable   string `json:"table"`\n\t// Create 为 true 时生成 CREATE TABLE（新建表）\n\tCreate bool `json:"create"`',
)

# 3) 在「// ---- 字段 ----」前插入 CREATE 分支
OLD = """	isMySQL := typ == conn.TypeMySQL
	tbl := qualified(typ, req.Schema, req.Table)
	var out []string

	// ---- 字段 ----"""
NEW = """	isMySQL := typ == conn.TypeMySQL
	tbl := qualified(typ, req.Schema, req.Table)
	var out []string

	// ---- 新建表 ----
	if req.Create {
		if len(req.AddColumns) == 0 {
			return nil, errors.New("新建表至少需要一个字段")
		}
		var defs []string
		var pks []string
		for _, c := range req.AddColumns {
			if err := checkIdent("字段名", c.Name); err != nil {
				return nil, err
			}
			if err := checkType(c.Type); err != nil {
				return nil, err
			}
			if c.Default != nil {
				if err := checkDefault(*c.Default); err != nil {
					return nil, err
				}
			}
			d := quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
			if isMySQL && c.Comment != "" {
				d += " COMMENT " + sqlStr(c.Comment)
			}
			defs = append(defs, d)
			if c.PrimaryKey {
				pks = append(pks, quote(typ, c.Name))
			}
		}
		if len(pks) > 0 {
			defs = append(defs, "PRIMARY KEY ("+strings.Join(pks, ", ")+")")
		}
		out = append(out, fmt.Sprintf("CREATE TABLE %s (\\n  %s\\n)", tbl, strings.Join(defs, ",\\n  ")))

		if !isMySQL {
			for _, c := range req.AddColumns {
				if c.Comment != "" {
					out = append(out, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s",
						tbl, quote(typ, c.Name), sqlStr(c.Comment)))
				}
			}
		}

		// 索引 / 外键 / 检查 继续走下面的公共逻辑（跳过 ADD COLUMN 段）
		goto constraints
	}

	// ---- 字段 ----"""
assert OLD in s, "锚点未匹配"
s = s.replace(OLD, NEW, 1)

# 4) 在索引段前加 label，并让非 Create 分支自然落入
s = s.replace(
    "\t// ---- 索引 ----\n",
    "constraints:\n\t// ---- 索引 ----\n",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
