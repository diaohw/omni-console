# -*- coding: utf-8 -*-
"""MySQL DDL 保真：表注释内联进 CREATE；可空无默认值的列显式 DEFAULT NULL。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

# 1) 表注释内联（MySQL 的 CREATE TABLE 支持 COMMENT=）
s = s.replace(
    """			if req.RowFormat != "" {
				createSQL += " ROW_FORMAT=" + req.RowFormat
			}
		}""",
    """			if req.RowFormat != "" {
				createSQL += " ROW_FORMAT=" + req.RowFormat
			}
			if req.Comment != nil {
				createSQL += " COMMENT=" + sqlStr(*req.Comment)
			}
		}""",
    1,
)

# 2) Create 时不再单独 ALTER 表注释（MySQL 已内联）
s = s.replace(
    """		} else if req.Comment != nil {
			out = append(out, fmt.Sprintf("ALTER TABLE %s COMMENT = %s", tbl, sqlStr(*req.Comment)))
		}""",
    """		}""",
    1,
)

# 3) MySQL 可空且无默认值 → 显式 DEFAULT NULL（与 SHOW CREATE TABLE 一致）
s = s.replace(
    """			d := quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default) + onUpdateExpr(c)""",
    """			d := quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
			if isMySQL && c.Nullable && d == quote(typ, c.Name)+" "+typeExpr(c)+" NULL" {
				d += " DEFAULT NULL"
			}
			d += onUpdateExpr(c)""",
    1,
)

# 4) ADD COLUMN 同样处理
s = s.replace(
    """		s := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s%s%s",
			tbl, quote(typ, c.Name), typeExpr(c), nullableExpr(c.Nullable), defaultExpr(c.Default), onUpdateExpr(c))""",
    """		colDef := typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
		if isMySQL && c.Nullable && defaultExpr(c.Default) == "" {
			colDef += " DEFAULT NULL"
		}
		s := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s",
			tbl, quote(typ, c.Name), colDef, onUpdateExpr(c))""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
