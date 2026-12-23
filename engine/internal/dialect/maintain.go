package dialect

import (
	"fmt"
	"strings"

	"omni-console/engine/internal/conn"
)

// MaintenanceOp 一种表维护操作（按方言能力给出，前端据此渲染菜单）。
type MaintenanceOp struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Hint 菜单上的补充说明（如「重建索引，锁表」）
	Hint string `json:"hint,omitempty"`
}

// maintenanceOps 各方言支持的维护操作。
// 未列出的方言（Redis/Mongo 等）不支持表维护。
var maintenanceOps = map[conn.ConnType][]MaintenanceOp{
	conn.TypeMySQL: {
		{Key: "optimize", Label: "优化表", Hint: "重建表并回收空间"},
		{Key: "analyze", Label: "分析表", Hint: "更新索引统计信息"},
		{Key: "check", Label: "检查表", Hint: "检查表与索引一致性"},
		{Key: "repair", Label: "修复表", Hint: "修复损坏的表（仅 MyISAM 等引擎有效）"},
	},
	conn.TypePostgres: {
		{Key: "vacuum", Label: "VACUUM", Hint: "回收死元组占用的空间"},
		{Key: "vacuumFull", Label: "VACUUM FULL", Hint: "重写整表，锁表且耗时"},
		{Key: "analyze", Label: "ANALYZE", Hint: "收集统计信息，供优化器使用"},
		{Key: "reindex", Label: "重建索引", Hint: "REINDEX TABLE，锁表"},
	},
	conn.TypeDM: {
		{Key: "analyze", Label: "收集统计信息", Hint: "SP_TAB_STAT_INIT，更新表统计信息"},
	},
	conn.TypeClickHouse: {
		{Key: "optimize", Label: "合并数据分片", Hint: "触发 MergeTree 后台合并，释放已删除数据"},
		{Key: "optimizeFinal", Label: "OPTIMIZE FINAL", Hint: "强制合并到单个分片（耗时、占用 IO，锁表）"},
		{Key: "optimizeDeduplicate", Label: "去重合并", Hint: "OPTIMIZE ... DEDUPLICATE，合并重复行（ReplacingMergeTree 等引擎）"},
	},
}

// MaintenanceOpsOf 返回方言支持的维护操作；不支持的方言返回空切片。
func MaintenanceOpsOf(typ conn.ConnType) []MaintenanceOp {
	if ops, ok := maintenanceOps[typ]; ok {
		return ops
	}
	return []MaintenanceOp{}
}

// maintainableIdent 校验标识符（维护语句无法参数化，只能拼字符串）。
// 允许中文、连字符等（达梦模式名常见 RY-CLOUD 这类），只排除控制字符、引号、
// 反斜杠与语句分隔符；引号由 q()/sqlStr() 负责转义。
func maintainableIdent(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == '"' || r == '\'' || r == '`' || r == '\\' || r == ';' || r == '/' {
			return false
		}
	}
	return true
}

// sqlStr 转义字符串字面量里的单引号。
func sqlStr(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

// BuildMaintenance 生成维护语句。返回多条时按顺序执行。
func BuildMaintenance(typ conn.ConnType, op, schema, table string) ([]string, error) {
	if !maintainableIdent(table) {
		return nil, fmt.Errorf("非法表名：%s", table)
	}
	if schema != "" && !maintainableIdent(schema) {
		return nil, fmt.Errorf("非法模式名：%s", schema)
	}

	q := func(name string) string {
		if typ == conn.TypeMySQL || typ == conn.TypeClickHouse {
			return "`" + name + "`"
		}
		return `"` + name + `"`
	}
	target := q(table)
	if schema != "" {
		target = q(schema) + "." + q(table)
	}

	switch typ {
	case conn.TypeMySQL:
		switch op {
		case "optimize":
			return []string{"OPTIMIZE TABLE " + target}, nil
		case "analyze":
			return []string{"ANALYZE TABLE " + target}, nil
		case "check":
			return []string{"CHECK TABLE " + target}, nil
		case "repair":
			return []string{"REPAIR TABLE " + target}, nil
		}
	case conn.TypePostgres:
		switch op {
		case "vacuum":
			return []string{"VACUUM " + target}, nil
		case "vacuumFull":
			return []string{"VACUUM FULL " + target}, nil
		case "analyze":
			return []string{"ANALYZE " + target}, nil
		case "reindex":
			return []string{"REINDEX TABLE " + target}, nil
		}
	case conn.TypeDM:
		switch op {
		case "analyze":
			// 达梦没有 MySQL 的 ANALYZE TABLE 语法（实测报 -2007 语法分析出错），
			// 用内置过程 SP_TAB_STAT_INIT 收集表统计信息。
			if schema == "" {
				return nil, fmt.Errorf("达梦收集统计信息需要指定模式名")
			}
			return []string{"CALL SP_TAB_STAT_INIT('" + sqlStr(schema) + "', '" + sqlStr(table) + "')"}, nil
		}
	case conn.TypeClickHouse:
		switch op {
		case "optimize":
			return []string{"OPTIMIZE TABLE " + target}, nil
		case "optimizeFinal":
			return []string{"OPTIMIZE TABLE " + target + " FINAL"}, nil
		case "optimizeDeduplicate":
			// 不带 BY 时按 ORDER BY 键去重（所有列），仅对替换/折叠系列 MergeTree 引擎生效
			return []string{"OPTIMIZE TABLE " + target + " DEDUPLICATE"}, nil
		}
	}
	return nil, fmt.Errorf("连接类型 %s 不支持维护操作 %s", typ, op)
}

// MaintenanceSupported 判断方言是否支持该维护操作。
func MaintenanceSupported(typ conn.ConnType, op string) bool {
	for _, it := range MaintenanceOpsOf(typ) {
		if it.Key == op {
			return true
		}
	}
	return false
}

// joinOps 供日志/错误信息使用。
func joinOps(ops []MaintenanceOp) string {
	keys := make([]string, 0, len(ops))
	for _, it := range ops {
		keys = append(keys, it.Key)
	}
	return strings.Join(keys, ",")
}
