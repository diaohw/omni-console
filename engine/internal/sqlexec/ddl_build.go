package sqlexec

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"omni-console/engine/internal/conn"
)

// mergeColumns 按 name 归并字段变更：
//
//	add     → drop   : 抵消（新加的又删了，什么也不做）
//	drop    → add    : 重建（DROP + ADD）
//	modify  → drop   : 只 DROP（原字段改了又删）
//	drop    → modify : 重建（DROP + ADD）
//	同向重复          : 取最后一次的定义
func mergeColumns(in []ColumnChange) []ColumnChange {
	sorted := append([]ColumnChange(nil), in...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Index < sorted[j].Index })

	type grp struct {
		dropIdx int // -1 表示没有 drop
		nonIdx  int // -1 表示没有 add/modify
		nonDrop ColumnChange
	}
	groups := map[string]*grp{}
	var order []string

	for _, c := range sorted {
		if c.Name == "" {
			continue
		}
		g, ok := groups[c.Name]
		if !ok {
			g = &grp{dropIdx: -1, nonIdx: -1}
			groups[c.Name] = g
			order = append(order, c.Name)
		}
		if strings.EqualFold(c.Action, ActionDrop) {
			if g.dropIdx < 0 {
				g.dropIdx = c.Index
			}
			continue
		}
		if g.nonIdx < 0 {
			g.nonIdx = c.Index
		}
		g.nonDrop = c // 同向取最后一次定义
	}

	out := make([]ColumnChange, 0, len(order))
	for _, name := range order {
		g := groups[name]
		switch {
		case g.dropIdx < 0:
			out = append(out, g.nonDrop)
		case g.nonIdx < 0:
			out = append(out, ColumnChange{Index: g.dropIdx, Action: ActionDrop, Name: name})
		case g.nonIdx > g.dropIdx:
			// 先删后加/改 → 重建
			out = append(out, ColumnChange{Index: g.dropIdx, Action: ActionDrop, Name: name})
			c := g.nonDrop
			c.Action = ActionAdd
			out = append(out, c)
		default:
			// 先加/改后删
			if strings.EqualFold(g.nonDrop.Action, ActionAdd) {
				continue // 新加的又删掉 → 抵消
			}
			out = append(out, ColumnChange{Index: g.dropIdx, Action: ActionDrop, Name: name})
		}
	}
	return out
}

// mergeSimple 归并只有 add / drop 两类操作的集合（索引 / 外键 / 检查 / 触发器）。
//
//	add  → drop : 抵消
//	drop → add  : 重建（DROP + ADD）
func mergeSimple[T any](
	in []T,
	index func(T) int,
	name func(T) string,
	isDrop func(T) bool,
	mkDrop func(name string, idx int) T,
) []T {
	sorted := append([]T(nil), in...)
	sort.SliceStable(sorted, func(i, j int) bool { return index(sorted[i]) < index(sorted[j]) })

	type grp struct {
		dropIdx int
		addIdx  int
		addVal  T
	}
	groups := map[string]*grp{}
	var order []string

	for _, it := range sorted {
		n := name(it)
		if n == "" {
			continue
		}
		g, ok := groups[n]
		if !ok {
			g = &grp{dropIdx: -1, addIdx: -1}
			groups[n] = g
			order = append(order, n)
		}
		if isDrop(it) {
			if g.dropIdx < 0 {
				g.dropIdx = index(it)
			}
			continue
		}
		if g.addIdx < 0 {
			g.addIdx = index(it)
		}
		g.addVal = it
	}

	out := make([]T, 0, len(order))
	for _, n := range order {
		g := groups[n]
		switch {
		case g.dropIdx < 0:
			out = append(out, g.addVal)
		case g.addIdx < 0:
			out = append(out, mkDrop(n, g.dropIdx))
		case g.addIdx > g.dropIdx:
			// 先删后加 → 重建
			out = append(out, mkDrop(n, g.dropIdx))
			out = append(out, g.addVal)
		default:
			// 先加后删 → 抵消
		}
	}
	return out
}

// byAction 按 action 分组。
func byAction[T any](items []T, action func(T) string, want string) []T {
	var out []T
	for _, it := range items {
		if strings.EqualFold(action(it), want) {
			out = append(out, it)
		}
	}
	return out
}

// BuildAlterStatements 根据方言把结构化变更翻译成 SQL 列表。
// 执行顺序：删除字段 → 改名 → 新增字段 → 修改字段 → 索引 → 外键 → 检查 → 触发器 → 表注释
func BuildAlterStatements(typ conn.ConnType, req *TableAlterReq) ([]string, error) {
	if req == nil {
		return nil, errors.New("缺少变更内容")
	}
	if err := checkIdent("表名", req.Table); err != nil {
		return nil, err
	}
	if req.Schema != "" {
		if err := checkIdent("模式名", req.Schema); err != nil {
			return nil, err
		}
	}

	isMySQL := typ == conn.TypeMySQL
	isDM := typ == conn.TypeDM
	tbl := qualified(typ, req.Schema, req.Table)
	var out []string

	cols := mergeColumns(req.Columns)
	adds := byAction(cols, func(c ColumnChange) string { return c.Action }, ActionAdd)
	mods := byAction(cols, func(c ColumnChange) string { return c.Action }, ActionModify)
	drops := byAction(cols, func(c ColumnChange) string { return c.Action }, ActionDrop)

	// ---- 新建表 ----
	if req.Create {
		if len(adds) == 0 {
			return nil, errors.New("新建表至少需要一个字段")
		}
		var defs, pks []string
		for _, c := range adds {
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
			// 达梦要求 IDENTITY 紧跟类型，放在 NOT NULL / DEFAULT 之前
			var d string
			if isDM {
				d = quote(typ, c.Name) + " " + typeExpr(c) + autoIncExpr(typ, c) +
					nullableExpr(c.Nullable) + defaultExpr(c.Default)
			} else {
				d = quote(typ, c.Name) + " " + typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
				if isMySQL && c.Nullable && d == quote(typ, c.Name)+" "+typeExpr(c)+" NULL" {
					d += " DEFAULT NULL"
				}
				d += autoIncExpr(typ, c) + onUpdateExpr(c)
			}
			if isMySQL && c.Comment != "" {
				d += " COMMENT " + sqlStr(c.Comment)
			}
			defs = append(defs, d)
			if c.PrimaryKey {
				col := quote(typ, c.Name)
				if c.PKDesc && isMySQL {
					col += " DESC"
				}
				pks = append(pks, col)
			}
		}
		if len(pks) > 0 {
			defs = append(defs, "PRIMARY KEY ("+strings.Join(pks, ", ")+")")
		}
		createSQL := fmt.Sprintf("CREATE TABLE %s (\n  %s\n)", tbl, strings.Join(defs, ",\n  "))
		if isMySQL {
			if req.Engine != "" {
				createSQL += " ENGINE=" + req.Engine
			}
			if req.Charset != "" {
				createSQL += " DEFAULT CHARSET=" + req.Charset
			}
			if req.Collation != "" {
				createSQL += " COLLATE=" + req.Collation
			}
			if req.RowFormat != "" {
				createSQL += " ROW_FORMAT=" + req.RowFormat
			}
			if req.Comment != nil {
				createSQL += " COMMENT=" + sqlStr(*req.Comment)
			}
		}
		out = append(out, createSQL)

		if !isMySQL {
			for _, c := range adds {
				if c.Comment != "" {
					out = append(out, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s",
						tbl, quote(typ, c.Name), sqlStr(c.Comment)))
				}
			}
			if req.Comment != nil {
				out = append(out, fmt.Sprintf("COMMENT ON TABLE %s IS %s", tbl, sqlStr(*req.Comment)))
			}
		}

		adds, mods, drops = nil, nil, nil
	}

	// ---- 1. 删除字段 ----
	for _, c := range drops {
		if err := checkIdent("字段名", c.Name); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", tbl, quote(typ, c.Name)))
	}

	// ---- 2. 改名（modify 且 oldName 不同）----
	renamed := map[string]bool{}
	for _, c := range mods {
		if c.OldName == "" || c.OldName == c.Name {
			continue
		}
		if err := checkIdent("原字段名", c.OldName); err != nil {
			return nil, err
		}
		if err := checkIdent("新字段名", c.Name); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s",
			tbl, quote(typ, c.OldName), quote(typ, c.Name)))
		renamed[c.Name] = true
	}

	// ---- 3. 新增字段 ----
	for _, c := range adds {
		if err := checkIdent("字段名", c.Name); err != nil {
			return nil, err
		}
		// 已有数据的表：非空且无默认值的列无法为历史行填充值
		// MySQL 会隐式填 0/'' ，PostgreSQL / 达梦 会直接报 23502
		if !isMySQL && !c.Nullable && (c.Default == nil || strings.TrimSpace(*c.Default) == "") && len(req.Columns) > 0 {
			return nil, fmt.Errorf(
				"新增非空字段 %q 必须指定默认值：表中已有数据，%s 无法为历史行填充 NULL。请设置默认值，或允许该字段为 NULL",
				c.Name, strings.ToUpper(string(typ)))
		}
		if err := checkType(c.Type); err != nil {
			return nil, err
		}
		if c.Default != nil {
			if err := checkDefault(*c.Default); err != nil {
				return nil, err
			}
		}
		colDef := typeExpr(c) + nullableExpr(c.Nullable) + defaultExpr(c.Default)
		if isMySQL && c.Nullable && defaultExpr(c.Default) == "" {
			colDef += " DEFAULT NULL"
		}
		s := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s%s",
			tbl, quote(typ, c.Name), colDef, autoIncExpr(typ, c), onUpdateExpr(c))
		if isMySQL && c.Comment != "" {
			s += " COMMENT " + sqlStr(c.Comment)
		}
		out = append(out, s)
		if !isMySQL && c.Comment != "" {
			out = append(out, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s",
				tbl, quote(typ, c.Name), sqlStr(c.Comment)))
		}
	}

	// ---- 4. 修改字段（改名已单独处理，这里只管类型/可空/默认/注释）----
	for _, c := range mods {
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
		if isMySQL {
			s := fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s %s%s%s%s",
				tbl, quote(typ, c.Name), typeExpr(c), nullableExpr(c.Nullable), defaultExpr(c.Default), onUpdateExpr(c))
			if c.Comment != "" {
				s += " COMMENT " + sqlStr(c.Comment)
			}
			out = append(out, s)
			continue
		}
		if isDM {
			// 达梦沿 Oracle 语义：一条 MODIFY 同时改类型/可空/默认值
			out = append(out, fmt.Sprintf("ALTER TABLE %s MODIFY %s %s%s%s",
				tbl, quote(typ, c.Name), typeExpr(c), nullableExpr(c.Nullable), defaultExpr(c.Default)))
			if c.Comment != "" {
				out = append(out, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s",
					tbl, quote(typ, c.Name), sqlStr(c.Comment)))
			}
			continue
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE %s",
			tbl, quote(typ, c.Name), typeExpr(c)))
		if c.Nullable {
			out = append(out, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s DROP NOT NULL", tbl, quote(typ, c.Name)))
		} else {
			out = append(out, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET NOT NULL", tbl, quote(typ, c.Name)))
		}
		if c.Default != nil && strings.TrimSpace(*c.Default) != "" {
			out = append(out, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET DEFAULT %s",
				tbl, quote(typ, c.Name), strings.TrimSpace(*c.Default)))
		}
		if c.Comment != "" {
			out = append(out, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s",
				tbl, quote(typ, c.Name), sqlStr(c.Comment)))
		}
	}

	// ---- 5. 索引：先删后加 ----
	ixs := mergeSimple(req.Indexes,
		func(x IndexChange) int { return x.Index },
		func(x IndexChange) string { return x.Name },
		func(x IndexChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) IndexChange {
			return IndexChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	for _, ix := range byAction(ixs, func(x IndexChange) string { return x.Action }, ActionDrop) {
		if err := checkIdent("索引名", ix.Name); err != nil {
			return nil, err
		}
		if isMySQL {
			out = append(out, fmt.Sprintf("DROP INDEX %s ON %s", quote(typ, ix.Name), tbl))
		} else {
			out = append(out, fmt.Sprintf("DROP INDEX %s", quote(typ, ix.Name)))
		}
	}
	for _, ix := range byAction(ixs, func(x IndexChange) string { return x.Action }, ActionAdd) {
		if err := checkIdent("索引名", ix.Name); err != nil {
			return nil, err
		}
		if len(ix.Columns) == 0 {
			return nil, fmt.Errorf("索引 %s 未指定字段", ix.Name)
		}
		cols := make([]string, 0, len(ix.Columns)+len(ix.Expressions))
		for i, c := range ix.Columns {
			if err := checkIdent("索引字段", c); err != nil {
				return nil, err
			}
			// 前缀索引：col(10)
			if i < len(ix.SubParts) && ix.SubParts[i] > 0 {
				cols = append(cols, fmt.Sprintf("%s(%d)", quote(typ, c), ix.SubParts[i]))
			} else {
				cols = append(cols, quote(typ, c))
			}
		}
		// 表达式索引（MySQL 需要双括号）
		for _, e := range ix.Expressions {
			expr := strings.TrimSpace(e)
			if expr == "" {
				continue
			}
			if isMySQL {
				cols = append(cols, "("+expr+")")
			} else {
				cols = append(cols, expr)
			}
		}
		if len(cols) == 0 {
			return nil, fmt.Errorf("索引 %s 未指定字段", ix.Name)
		}
		uniq := ""
		if ix.Unique {
			uniq = "UNIQUE "
		}
		create := fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)",
			uniq, quote(typ, ix.Name), tbl, strings.Join(cols, ", "))
		if !isMySQL {
			if ix.Method != "" {
				create += " USING " + strings.ToUpper(ix.Method)
			}
			if ix.Where != "" {
				create += " WHERE " + ix.Where
			}
		} else if ix.Comment != "" {
			create += " COMMENT " + sqlStr(ix.Comment)
		}
		out = append(out, create)
	}

	// ---- 6. 外键：先删后加 ----
	fks := mergeSimple(req.ForeignKeys,
		func(x ForeignKeyChange) int { return x.Index },
		func(x ForeignKeyChange) string { return x.Name },
		func(x ForeignKeyChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) ForeignKeyChange {
			return ForeignKeyChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	for _, fk := range byAction(fks, func(x ForeignKeyChange) string { return x.Action }, ActionDrop) {
		if err := checkIdent("约束名", fk.Name); err != nil {
			return nil, err
		}
		if isMySQL {
			out = append(out, fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s", tbl, quote(typ, fk.Name)))
		} else {
			out = append(out, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s", tbl, quote(typ, fk.Name)))
		}
	}
	for _, fk := range byAction(fks, func(x ForeignKeyChange) string { return x.Action }, ActionAdd) {
		for _, v := range []struct{ kind, val string }{
			{"约束名", fk.Name}, {"本表字段", fk.Column},
			{"引用表", fk.RefTable}, {"引用字段", fk.RefColumn},
		} {
			if err := checkIdent(v.kind, v.val); err != nil {
				return nil, err
			}
		}
		s := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
			tbl, quote(typ, fk.Name), quote(typ, fk.Column),
			qualified(typ, req.Schema, fk.RefTable), quote(typ, fk.RefColumn))
		if fk.OnDelete != "" {
			if err := checkType(fk.OnDelete); err != nil {
				return nil, err
			}
			s += " ON DELETE " + strings.ToUpper(fk.OnDelete)
		}
		if fk.OnUpdate != "" {
			if err := checkType(fk.OnUpdate); err != nil {
				return nil, err
			}
			s += " ON UPDATE " + strings.ToUpper(fk.OnUpdate)
		}
		out = append(out, s)
	}

	// ---- 7. 检查约束：先删后加 ----
	cks := mergeSimple(req.Checks,
		func(x CheckChange) int { return x.Index },
		func(x CheckChange) string { return x.Name },
		func(x CheckChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) CheckChange {
			return CheckChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	for _, ck := range byAction(cks, func(x CheckChange) string { return x.Action }, ActionDrop) {
		if err := checkIdent("约束名", ck.Name); err != nil {
			return nil, err
		}
		if isMySQL {
			out = append(out, fmt.Sprintf("ALTER TABLE %s DROP CHECK %s", tbl, quote(typ, ck.Name)))
		} else {
			out = append(out, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s", tbl, quote(typ, ck.Name)))
		}
	}
	for _, ck := range byAction(cks, func(x CheckChange) string { return x.Action }, ActionAdd) {
		if err := checkIdent("约束名", ck.Name); err != nil {
			return nil, err
		}
		if strings.TrimSpace(ck.Expression) == "" {
			return nil, fmt.Errorf("检查约束 %s 缺少表达式", ck.Name)
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s)",
			tbl, quote(typ, ck.Name), ck.Expression))
	}

	// ---- 8. 触发器（仅删除）----
	trgs := mergeSimple(req.Triggers,
		func(x TriggerChange) int { return x.Index },
		func(x TriggerChange) string { return x.Name },
		func(x TriggerChange) bool { return true }, // 触发器只有 drop
		func(n string, i int) TriggerChange {
			return TriggerChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	for _, trg := range trgs {
		if err := checkIdent("触发器名", trg.Name); err != nil {
			return nil, err
		}
		if isMySQL || isDM {
			// 达梦的触发器挂在模式上（没有 PG 的 ON table 子句）
			out = append(out, fmt.Sprintf("DROP TRIGGER %s", quote(typ, trg.Name)))
		} else {
			out = append(out, fmt.Sprintf("DROP TRIGGER %s ON %s", quote(typ, trg.Name), tbl))
		}
	}

	// ---- 9. 表注释 ----
	if req.Comment != nil && !req.Create {
		if isMySQL {
			out = append(out, fmt.Sprintf("ALTER TABLE %s COMMENT = %s", tbl, sqlStr(*req.Comment)))
		} else {
			out = append(out, fmt.Sprintf("COMMENT ON TABLE %s IS %s", tbl, sqlStr(*req.Comment)))
		}
	}

	_ = renamed
	return out, nil
}

// BuildRenameStatements 生成重命名表的 SQL。
func BuildRenameStatements(typ conn.ConnType, schema, table, newName string) ([]string, error) {
	if err := checkIdent("表名", table); err != nil {
		return nil, err
	}
	if err := checkIdent("新表名", newName); err != nil {
		return nil, err
	}
	old := qualByType(typ, schema, table)
	nw := qualByType(typ, schema, newName)
	if typ == conn.TypeMySQL {
		return []string{fmt.Sprintf("RENAME TABLE %s TO %s", old, nw)}, nil
	}
	if typ == conn.TypeDM {
		// 达梦的 RENAME 只接受新表名（不带模式前缀）
		return []string{fmt.Sprintf("ALTER TABLE %s RENAME TO %s", old, quote(typ, newName))}, nil
	}
	return []string{fmt.Sprintf("ALTER TABLE %s RENAME TO %s", old, quote(typ, newName))}, nil
}

// BuildDuplicateStatements 生成复制表（结构 + 可选数据）的 SQL。
// MySQL 用 CREATE TABLE ... LIKE；PG 用 CREATE TABLE ... (LIKE ... INCLUDING ALL)。
func BuildDuplicateStatements(typ conn.ConnType, schema, table, newName string, withData bool) ([]string, error) {
	if err := checkIdent("表名", table); err != nil {
		return nil, err
	}
	if err := checkIdent("新表名", newName); err != nil {
		return nil, err
	}
	old := qualByType(typ, schema, table)
	nw := qualByType(typ, schema, newName)

	var out []string
	switch typ {
	case conn.TypeMySQL:
		out = append(out, fmt.Sprintf("CREATE TABLE %s LIKE %s", nw, old))
	case conn.TypeDM:
		// 达梦没有 LIKE 复制语法，用 CTAS：只要结构时加恒假条件
		if withData {
			out = append(out, fmt.Sprintf("CREATE TABLE %s AS SELECT * FROM %s", nw, old))
			withData = false
		} else {
			out = append(out, fmt.Sprintf("CREATE TABLE %s AS SELECT * FROM %s WHERE 1 = 0", nw, old))
		}
	default:
		out = append(out, fmt.Sprintf("CREATE TABLE %s (LIKE %s INCLUDING ALL)", nw, old))
	}
	if withData {
		out = append(out, fmt.Sprintf("INSERT INTO %s SELECT * FROM %s", nw, old))
	}
	return out, nil
}

// qualByType 按类型拼「schema.table」，与 qualify（需 Dialect）等价，
// 供不持有 Dialect 的纯 SQL 生成函数使用。
func qualByType(typ conn.ConnType, schema, table string) string {
	if schema != "" {
		return quote(typ, schema) + "." + quote(typ, table)
	}
	return quote(typ, table)
}
