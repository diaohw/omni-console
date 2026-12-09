# -*- coding: utf-8 -*-
"""去重改为按操作序列合并（区分 add→drop 与 drop→add）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s = io.open(P, encoding="utf-8").read()

start = s.index("// ---- 按 name 去重（后出现的覆盖先出现的）----")
end = s.index("// byAction 按 action 分组。")

NEW = '''// ---- 按 name 归并（区分操作先后，而不是简单"后者覆盖"）----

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
		dropIdx  int // -1 表示没有 drop
		nonIdx   int // -1 表示没有 add/modify
		nonDrop  ColumnChange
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

'''

s = s[:start] + NEW + s[end:]

# 调用处替换
s = s.replace(
    "	cols := dedupeColumns(req.Columns)",
    "	cols := mergeColumns(req.Columns)",
)
s = s.replace(
    "	ixs := dedupeIndexes(req.Indexes)",
    """	ixs := mergeSimple(req.Indexes,
		func(x IndexChange) int { return x.Index },
		func(x IndexChange) string { return x.Name },
		func(x IndexChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) IndexChange {
			return IndexChange{Index: i, Action: ActionDrop, Name: n}
		},
	)""",
)
s = s.replace(
    "	fks := dedupeForeignKeys(req.ForeignKeys)",
    """	fks := mergeSimple(req.ForeignKeys,
		func(x ForeignKeyChange) int { return x.Index },
		func(x ForeignKeyChange) string { return x.Name },
		func(x ForeignKeyChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) ForeignKeyChange {
			return ForeignKeyChange{Index: i, Action: ActionDrop, Name: n}
		},
	)""",
)
s = s.replace(
    "	cks := dedupeChecks(req.Checks)",
    """	cks := mergeSimple(req.Checks,
		func(x CheckChange) int { return x.Index },
		func(x CheckChange) string { return x.Name },
		func(x CheckChange) bool { return strings.EqualFold(x.Action, ActionDrop) },
		func(n string, i int) CheckChange {
			return CheckChange{Index: i, Action: ActionDrop, Name: n}
		},
	)""",
)
s = s.replace(
    "	for _, trg := range dedupeTriggers(req.Triggers) {",
    """	trgs := mergeSimple(req.Triggers,
		func(x TriggerChange) int { return x.Index },
		func(x TriggerChange) string { return x.Name },
		func(x TriggerChange) bool { return true }, // 触发器只有 drop
		func(n string, i int) TriggerChange {
			return TriggerChange{Index: i, Action: ActionDrop, Name: n}
		},
	)
	for _, trg := range trgs {""",
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
