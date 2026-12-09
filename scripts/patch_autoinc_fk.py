# -*- coding: utf-8 -*-
"""补 AUTO_INCREMENT 与外键级联行为到 DDL 生成链路。"""
import io

# ---------- ddl.go：ColumnChange 加 AutoIncrement，ForeignKeys 已支持 ----------
P1 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s1 = io.open(P1, encoding="utf-8").read()

s1 = s1.replace(
    """	// Charset 列级字符集
	Charset string `json:"charset,omitempty"`""",
    """	// Charset 列级字符集
	Charset string `json:"charset,omitempty"`
	// AutoIncrement 自增列（MySQL AUTO_INCREMENT / PG IDENTITY）
	AutoIncrement bool `json:"autoIncrement,omitempty"`""",
    1,
)

# 自增后缀（仅 MySQL 需要显式写）
s1 = s1.replace(
    """// onUpdateExpr MySQL 的 ON UPDATE（其它方言忽略）。""",
    """// autoIncExpr MySQL 的 AUTO_INCREMENT（其它方言通过 SERIAL/IDENTITY 表达）。
func autoIncExpr(typ conn.ConnType, c ColumnChange) string {
	if typ == conn.TypeMySQL && c.AutoIncrement {
		return " AUTO_INCREMENT"
	}
	return ""
}

// onUpdateExpr MySQL 的 ON UPDATE（其它方言忽略）。""",
    1,
)

# CREATE 分支
s1 = s1.replace(
    """			d := quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
			if isMySQL && c.Nullable && d == quote(typ, c.Name)+" "+typeExpr(c)+" NULL" {
				d += " DEFAULT NULL"
			}
			d += onUpdateExpr(c)""",
    """			d := quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
			if isMySQL && c.Nullable && d == quote(typ, c.Name)+" "+typeExpr(c)+" NULL" {
				d += " DEFAULT NULL"
			}
			d += autoIncExpr(typ, c) + onUpdateExpr(c)""",
    1,
)

# ADD COLUMN 分支
s1 = s1.replace(
    """		colDef := typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
		if isMySQL && c.Nullable && defaultExpr(c.Default) == "" {
			colDef += " DEFAULT NULL"
		}
		s := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s",
			tbl, quote(typ, c.Name), colDef, onUpdateExpr(c))""",
    """		colDef := typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
		if isMySQL && c.Nullable && defaultExpr(c.Default) == "" {
			colDef += " DEFAULT NULL"
		}
		s := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s%s",
			tbl, quote(typ, c.Name), colDef, autoIncExpr(typ, c), onUpdateExpr(c))""",
    1,
)

io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- snapshot.go：传 AutoIncrement 与外键级联 ----------
P2 = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s2 = io.open(P2, encoding="utf-8").read()

s2 = s2.replace(
    """			Charset:    c.Charset,
			OnUpdate:   c.OnUpdate,""",
    """			Charset:       c.Charset,
			OnUpdate:      c.OnUpdate,
			AutoIncrement: c.AutoIncrement,""",
    1,
)

s2 = s2.replace(
    """			def.ForeignKeys = append(def.ForeignKeys, ForeignKeyChange{
				Index:     i,
				Action:    ActionAdd,
				Name:      fk.Name,
				Column:    fk.Column,
				RefTable:  fk.RefTable,
				RefColumn: fk.RefColumn,
			})""",
    """			def.ForeignKeys = append(def.ForeignKeys, ForeignKeyChange{
				Index:     i,
				Action:    ActionAdd,
				Name:      fk.Name,
				Column:    fk.Column,
				RefTable:  fk.RefTable,
				RefColumn: fk.RefColumn,
				OnDelete:  fk.OnDelete,
				OnUpdate:  fk.OnUpdate,
			})""",
    1,
)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
