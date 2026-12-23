package sqlexec

import (
	"errors"
	"fmt"
	"regexp"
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
	// ClickHouse 的建表/变更语法与 MySQL / PG 差异较大（ENGINE 必填、ORDER BY 决定主键、
	// 无 NULL 约束、MODIFY COLUMN、跳过索引等），走独立构建器。
	if typ == conn.TypeClickHouse {
		return buildClickHouseAlter(req)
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
		create := fmt.Sprintf("CREATE %sINDEX %s ON %s",
			uniq, quote(typ, ix.Name), tbl)
		// PostgreSQL 的索引方法写在表名之后、列清单之前：
		//   CREATE INDEX i ON t USING btree (c)
		// 放到 (cols) 后面会直接语法错误（syntax error at or near "USING"）。
		if !isMySQL && ix.Method != "" {
			create += " USING " + strings.ToLower(ix.Method)
		}
		create += fmt.Sprintf(" (%s)", strings.Join(cols, ", "))
		if !isMySQL {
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
	if typ == conn.TypeMySQL || typ == conn.TypeClickHouse {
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
	case conn.TypeClickHouse:
		// ClickHouse：CREATE TABLE new AS old 复制结构（含引擎与排序键），数据再逐行 INSERT SELECT
		out = append(out, fmt.Sprintf("CREATE TABLE %s AS %s", nw, old))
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

// ---- ClickHouse 专用 DDL 构建 ----

// ClickHouse 类型/引擎/索引方法允许的字符集：足够覆盖 Nullable(Decimal(10, 2))、
// Enum8('a' = 1) / ReplicatedMergeTree('/p', 'r') 等，但不允许引号转义、分号等语句分隔符。
var (
	chTypeRe        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_ ]*(\([A-Za-z0-9_ (),'=.\-:]*\))?$`)
	chEngineRe      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*[ \t]*(\([A-Za-z0-9_ ,'/=.()\-]*\))?$`)
	chIndexMethodRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\([A-Za-z0-9_ ,'=.\-]*\))?$`)
)

// chColumnType 由列变更得出 ClickHouse 列类型：
//   - RawType（元数据原始类型，如 Nullable(Decimal(10, 2))）优先，保真；
//   - Nullable 开关直接映射为 Nullable(...) 包装/解包（ClickHouse 用类型表达可空，不写 NULL/NOT NULL）；
//   - 没有 RawType 时可用 Type + Length/Scale 拼常见类型。
func chColumnType(c ColumnChange) (string, error) {
	raw := strings.TrimSpace(c.RawType)
	t := raw
	if t == "" {
		t = strings.TrimSpace(c.Type)
		low := strings.ToLower(t)
		// 表设计器提交的是小写选项名（string / uint64 / decimal ...），而 ClickHouse
		// 类型名区分大小写（uint64 会报 Unknown data type family）。先对已知类型做规范化。
		// 前端没有参数输入框的复合类型给合理默认值，保证下拉里每一项都能直接建表。
		if !strings.Contains(t, "(") {
			switch low {
			case "decimal", "numeric":
				if c.Length > 0 {
					if c.Scale > 0 {
						t = fmt.Sprintf("Decimal(%d,%d)", c.Length, c.Scale)
					} else {
						t = fmt.Sprintf("Decimal(%d)", c.Length)
					}
				} else {
					t = "Decimal(18,4)"
				}
				low = "decimal"
			case "datetime64":
				if c.Length > 0 {
					t = fmt.Sprintf("DateTime64(%d)", c.Length)
				} else {
					t = "DateTime64(3)"
				}
			case "array":
				t = "Array(String)"
			case "map":
				t = "Map(String, String)"
			case "tuple":
				t = "Tuple(String)"
			case "lowcardinality":
				t = "LowCardinality(String)"
			case "fixedstring":
				if c.Length > 0 {
					t = fmt.Sprintf("FixedString(%d)", c.Length)
				}
			}
		}
		t = chCanonicalType(t)
	} else {
		// RawType 也可能来自其它客户端的小写写法
		t = chCanonicalType(t)
	}
	t = strings.TrimSpace(t)
	if t == "" {
		return "", fmt.Errorf("字段 %s 缺少类型", c.Name)
	}
	if !chTypeRe.MatchString(t) {
		return "", fmt.Errorf("字段类型非法: %q", t)
	}
	// 可空在 ClickHouse 里只由最外层 Nullable(...)（或 LowCardinality(Nullable(...))）表达：
	// 先剥掉外层包装得到核心类型，再按本次的 Nullable 开关重新包裹，避免出现
	// Nullable(Array(...)) / Nullable(LowCardinality(String)) 这类非法嵌套。
	lc := false
	for {
		if inner, ok := chOuterWrapped(t, "lowcardinality"); ok {
			lc = true
			t = inner
			continue
		}
		if inner, ok := chOuterWrapped(t, "nullable"); ok {
			t = inner
			continue
		}
		break
	}
	if c.Nullable {
		if !chNullableCapable(t) {
			return "", fmt.Errorf("字段 %s 的类型 %s 不能直接设为可空（ClickHouse 只允许对元素类型使用 Nullable）", c.Name, t)
		}
		if lc {
			t = "LowCardinality(Nullable(" + t + "))"
		} else {
			t = "Nullable(" + t + ")"
		}
	} else if lc {
		t = "LowCardinality(" + t + ")"
	}
	if !chTypeRe.MatchString(t) {
		return "", fmt.Errorf("字段类型非法: %q", t)
	}
	return t, nil
}

// clickHouseTypeNames 小写 → ClickHouse 规范大小写（基础/复合/函数类型及常用别名）。
var clickHouseTypeNames = map[string]string{
	"string": "String", "fixedstring": "FixedString",
	"int8": "Int8", "int16": "Int16", "int32": "Int32", "int64": "Int64", "int128": "Int128", "int256": "Int256",
	"uint8": "UInt8", "uint16": "UInt16", "uint32": "UInt32", "uint64": "UInt64", "uint128": "UInt128", "uint256": "UInt256",
	"float32": "Float32", "float64": "Float64", "bfloat16": "BFloat16",
	"decimal": "Decimal", "decimal32": "Decimal32", "decimal64": "Decimal64", "decimal128": "Decimal128", "decimal256": "Decimal256",
	"bool": "Bool", "boolean": "Bool",
	"date": "Date", "date32": "Date32", "datetime": "DateTime", "datetime64": "DateTime64",
	"uuid": "UUID", "ipv4": "IPv4", "ipv6": "IPv6", "json": "JSON", "variant": "Variant", "dynamic": "Dynamic",
	"nullable": "Nullable", "lowcardinality": "LowCardinality", "array": "Array", "map": "Map", "tuple": "Tuple",
	"nested": "Nested", "enum8": "Enum8", "enum16": "Enum16", "interval": "Interval",
	"aggregatefunction": "AggregateFunction", "simpleaggregatefunction": "SimpleAggregateFunction",
	"nothing": "Nothing", "object": "Object", "point": "Point", "ring": "Ring", "polygon": "Polygon", "multipolygon": "MultiPolygon",
	"linestring": "LineString", "multilinestring": "MultiLineString",
	"int": "Int32", "integer": "Int32", "tinyint": "Int8", "smallint": "Int16", "bigint": "Int64", "float": "Float32",
	"double": "Float64", "varchar": "String", "char": "String", "text": "String", "timestamp": "DateTime",
}

// chCanonicalType 把类型表达式里的已知类型名统一成 ClickHouse 规范大小写，
// 单引号字符串、双引号/反引号标识符内部原样保留（如 Enum8('a' = 1)、Tuple(`x` String)）。
// 未知单词原样保留，交由 ClickHouse 校验。
func chCanonicalType(typ string) string {
	var b strings.Builder
	n := len(typ)
	for i := 0; i < n; {
		ch := typ[i]
		if ch == '\'' || ch == '"' || ch == '`' {
			quoteCh := ch
			j := i + 1
			for j < n {
				if typ[j] == '\\' && quoteCh == '\'' && j+1 < n {
					j += 2
					continue
				}
				if typ[j] == quoteCh {
					if quoteCh == '\'' && j+1 < n && typ[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			b.WriteString(typ[i:j])
			i = j
			continue
		}
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_' {
			j := i + 1
			for j < n {
				c := typ[j]
				if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
					j++
					continue
				}
				break
			}
			word := typ[i:j]
			if canon, ok := clickHouseTypeNames[strings.ToLower(word)]; ok {
				b.WriteString(canon)
			} else {
				b.WriteString(word)
			}
			i = j
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

// chOuterWrapped 若 typ 恰好被 name(...) 完整包裹（括号配对），返回内部类型。
func chOuterWrapped(typ, name string) (string, bool) {
	t := strings.TrimSpace(typ)
	prefix := name + "("
	if !strings.HasPrefix(strings.ToLower(t), prefix) || !strings.HasSuffix(t, ")") {
		return "", false
	}
	depth := 0
	for i := len(prefix) - 1; i < len(t); i++ {
		switch t[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if i == len(t)-1 {
					return strings.TrimSpace(t[len(prefix) : len(t)-1]), true
				}
				return "", false
			}
		}
	}
	return "", false
}

// chNullableCapable 判断核心类型能否包在 Nullable(...) 里。
// ClickHouse 不允许 Nullable 包裹 Array / Map / Tuple / 聚合函数类型等复合类型。
func chNullableCapable(t string) bool {
	base := t
	if i := strings.IndexByte(base, '('); i >= 0 {
		base = base[:i]
	}
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "array", "map", "tuple", "nested", "aggregatefunction", "simpleaggregatefunction",
		"object", "json", "variant", "dynamic", "nothing":
		return false
	}
	return true
}

// chColumnDef 生成列定义片段：`name` Type [DEFAULT expr] [COMMENT '...']。
func chColumnDef(c ColumnChange) (string, error) {
	if err := checkIdent("字段名", c.Name); err != nil {
		return "", err
	}
	typ, err := chColumnType(c)
	if err != nil {
		return "", err
	}
	if c.Default != nil {
		if d := strings.TrimSpace(*c.Default); d != "" {
			if err := checkDefault(d); err != nil {
				return "", err
			}
		}
	}
	def := quote(conn.TypeClickHouse, c.Name) + " " + typ + defaultExpr(c.Default)
	if c.Comment != "" {
		def += " COMMENT " + sqlStr(c.Comment)
	}
	return def, nil
}

// chEngine 归一化存储引擎并判断是否 MergeTree 家族（需要 ORDER BY，主键由排序列表达）。
func chEngine(req *TableAlterReq) (engine string, mergeTree bool, err error) {
	e := strings.TrimSpace(req.Engine)
	if e == "" {
		// ClickHouse 建表必须指定引擎，默认用最常用的 MergeTree
		return "MergeTree()", true, nil
	}
	if strings.HasPrefix(strings.ToLower(e), "engine") {
		e = strings.TrimSpace(e[len("engine"):])
		if strings.HasPrefix(e, "=") {
			e = strings.TrimSpace(e[1:])
		}
	}
	if !chEngineRe.MatchString(e) {
		return "", false, fmt.Errorf("非法的存储引擎: %q", req.Engine)
	}
	name := e
	if i := strings.Index(name, "("); i >= 0 {
		name = name[:i]
	}
	name = strings.TrimSpace(name)
	mergeTree = strings.Contains(strings.ToLower(name), "mergetree")
	if !strings.Contains(e, "(") && mergeTree {
		e += "()"
	}
	return e, mergeTree, nil
}

// chIndexExpr 生成 ADD INDEX 的表达式列表。
func chIndexExpr(ix IndexChange) (string, error) {
	parts := make([]string, 0, len(ix.Columns)+len(ix.Expressions))
	for _, c := range ix.Columns {
		if err := checkIdent("索引字段", c); err != nil {
			return "", err
		}
		parts = append(parts, quote(conn.TypeClickHouse, c))
	}
	for _, e := range ix.Expressions {
		expr := strings.TrimSpace(e)
		if expr == "" {
			continue
		}
		if strings.ContainsAny(expr, ";\x00\x01") {
			return "", fmt.Errorf("索引表达式含非法字符: %q", expr)
		}
		parts = append(parts, expr)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("索引 %s 未指定字段", ix.Name)
	}
	return strings.Join(parts, ", "), nil
}

// buildClickHouseAlter 把结构化变更翻译为 ClickHouse SQL：
//
//	CREATE TABLE ... ENGINE = <engine> [ORDER BY (...)]（主键列 → ORDER BY）
//	ALTER TABLE ... DROP / RENAME / ADD / MODIFY COLUMN
//	ALTER TABLE ... DROP / ADD INDEX (data skipping index)
//	ALTER TABLE ... MODIFY COMMENT
func buildClickHouseAlter(req *TableAlterReq) ([]string, error) {
	const typ = conn.TypeClickHouse
	if err := checkIdent("表名", req.Table); err != nil {
		return nil, err
	}
	if req.Schema != "" {
		if err := checkIdent("模式名", req.Schema); err != nil {
			return nil, err
		}
	}
	tbl := qualified(typ, req.Schema, req.Table)

	cols := mergeColumns(req.Columns)
	adds := byAction(cols, func(c ColumnChange) string { return c.Action }, ActionAdd)
	mods := byAction(cols, func(c ColumnChange) string { return c.Action }, ActionModify)
	drops := byAction(cols, func(c ColumnChange) string { return c.Action }, ActionDrop)

	var out []string

	// ---- 新建表 ----
	if req.Create {
		if len(adds) == 0 {
			return nil, errors.New("新建表至少需要一个字段")
		}
		defs := make([]string, 0, len(adds))
		var pks []string
		for _, c := range adds {
			d, err := chColumnDef(c)
			if err != nil {
				return nil, err
			}
			defs = append(defs, d)
			if c.PrimaryKey {
				pks = append(pks, quote(typ, c.Name))
			}
		}
		engine, mergeTree, err := chEngine(req)
		if err != nil {
			return nil, err
		}
		create := fmt.Sprintf("CREATE TABLE %s (\n  %s\n) ENGINE = %s", tbl, strings.Join(defs, ",\n  "), engine)
		if mergeTree {
			if len(pks) > 0 {
				// MergeTree 的主键即排序键：PRIMARY KEY (cols) / ORDER BY tuple() 均可，这里写 ORDER BY
				create += " ORDER BY (" + strings.Join(pks, ", ") + ")"
			} else {
				create += " ORDER BY tuple()"
			}
		}
		if req.Comment != nil {
			create += " COMMENT " + sqlStr(*req.Comment)
		}
		out = append(out, create)
		adds, mods, drops = nil, nil, nil
	}

	// ---- 1. 删除字段 ----
	for _, c := range drops {
		if err := checkIdent("字段名", c.Name); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", tbl, quote(typ, c.Name)))
	}

	// ---- 2. 改名 ----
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
	}

	// ---- 3. 新增字段（ClickHouse 非空列由类型决定，历史行自动填类型默认值，不强制 DEFAULT）----
	for _, c := range adds {
		d, err := chColumnDef(c)
		if err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", tbl, d))
	}

	// ---- 4. 修改字段：一条 MODIFY COLUMN 同时覆盖类型 / 默认值 / 注释 ----
	for _, c := range mods {
		d, err := chColumnDef(c)
		if err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s", tbl, d))
	}

	// ---- 5. 索引（data skipping indices）：先删后加 ----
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
		out = append(out, fmt.Sprintf("ALTER TABLE %s DROP INDEX %s", tbl, quote(typ, ix.Name)))
	}
	for _, ix := range byAction(ixs, func(x IndexChange) string { return x.Action }, ActionAdd) {
		if err := checkIdent("索引名", ix.Name); err != nil {
			return nil, err
		}
		if ix.Unique {
			return nil, fmt.Errorf("ClickHouse 不支持唯一索引 %s（唯一性需在应用层保证）", ix.Name)
		}
		expr, err := chIndexExpr(ix)
		if err != nil {
			return nil, err
		}
		method := strings.TrimSpace(ix.Method)
		if method == "" {
			method = "minmax"
		}
		if !chIndexMethodRe.MatchString(method) {
			return nil, fmt.Errorf("索引 %s 的类型非法: %q", ix.Name, ix.Method)
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s ADD INDEX %s %s TYPE %s GRANULARITY 1",
			tbl, quote(typ, ix.Name), expr, method))
	}

	// ---- 6. 外键 / 检查约束 / 触发器：ClickHouse 均不支持 ----
	fks := mergeSimple(req.ForeignKeys,
		func(x ForeignKeyChange) int { return x.Index },
		func(x ForeignKeyChange) string { return x.Name },
		func(x ForeignKeyChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) ForeignKeyChange {
			return ForeignKeyChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	if len(fks) > 0 {
		return nil, errors.New("ClickHouse 不支持外键约束")
	}
	cks := mergeSimple(req.Checks,
		func(x CheckChange) int { return x.Index },
		func(x CheckChange) string { return x.Name },
		func(x CheckChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) CheckChange {
			return CheckChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	if len(cks) > 0 {
		return nil, errors.New("ClickHouse 不支持独立的检查约束管理")
	}
	trgs := mergeSimple(req.Triggers,
		func(x TriggerChange) int { return x.Index },
		func(x TriggerChange) string { return x.Name },
		func(x TriggerChange) bool { return true },
		func(n string, i int) TriggerChange {
			return TriggerChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	if len(trgs) > 0 {
		return nil, errors.New("ClickHouse 不支持触发器")
	}

	// ---- 7. 表注释 ----
	if req.Comment != nil && !req.Create {
		out = append(out, fmt.Sprintf("ALTER TABLE %s MODIFY COMMENT %s", tbl, sqlStr(*req.Comment)))
	}

	return out, nil
}
