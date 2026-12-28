// Package policy 提供统一的 SQL/命令安全分析，供 HTTP 执行入口、
// 只读连接保护和后续生产环境确认/审计共用。
//
// 分析器是「保守」的：无法确定只读的语句一律按写操作处理；会跳过注释、
// 字符串与引用标识符，支持多语句、WITH CTE 写操作、EXPLAIN ANALYZE、
// SELECT ... FOR UPDATE / INTO OUTFILE 等场景。
package policy

import (
	"strings"
)

// Kind 语句大类。
const (
	KindRead        = "read"
	KindDML         = "dml"
	KindDDL         = "ddl"
	KindDCL         = "dcl"
	KindTCL         = "tcl"
	KindMaintenance = "maintenance"
	KindOther       = "other"
)

// Risk 风险级别（后续确认弹窗/生产保护可复用）。
const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

// Analysis 对一段 SQL 的分析结果。
type Analysis struct {
	ReadOnly       bool   `json:"readOnly"`
	Kind           string `json:"kind"`
	Risk           string `json:"risk"`
	StatementCount int    `json:"statementCount"`
	HasDDL         bool   `json:"hasDDL"`
	HasWrite       bool   `json:"hasWrite"`
	Reason         string `json:"reason,omitempty"`
}

// IsReadOnly 返回该 SQL 在只读连接下是否允许执行。
func IsReadOnly(sqlText, dbType string) bool {
	return Analyze(sqlText, dbType).ReadOnly
}

// IsDDL 判断是否包含结构变更语句（用于审计）。
func IsDDL(sqlText, dbType string) bool {
	return Analyze(sqlText, dbType).HasDDL
}

// Analyze 分析 SQL 文本。dbType 为连接类型（mysql / postgresql / dm / clickhouse），
// 用于决定字符串/注释的词法差异。
func Analyze(sqlText, dbType string) Analysis {
	stmts := splitStatements(sqlText, strings.ToLower(dbType))
	if len(stmts) == 0 {
		return Analysis{ReadOnly: false, Kind: KindOther, Risk: RiskMedium}
	}

	res := Analysis{ReadOnly: true, Kind: KindRead, Risk: RiskLow, StatementCount: len(stmts)}
	kinds := make([]string, 0, len(stmts))
	for _, toks := range stmts {
		kind, readOnly, reason, destructive := analyzeStatement(toks)
		kinds = append(kinds, kind)
		if !readOnly {
			res.ReadOnly = false
		}
		if kind == KindDDL {
			res.HasDDL = true
		}
		if !readOnly {
			res.HasWrite = true
		}
		if destructive && res.Reason == "" {
			res.Reason = reason
		} else if res.Reason == "" && reason != "" {
			res.Reason = reason
		}
	}
	if !res.ReadOnly {
		res.Kind = mostSevere(kinds)
		res.Risk = classifyRisk(sqlText, dbType, stmts, kinds, res.Reason)
		if res.Risk == "" {
			res.Risk = RiskMedium
		}
	}
	return res
}

func mostSevere(kinds []string) string {
	rank := map[string]int{
		KindRead: 0, KindTCL: 1, KindOther: 2, KindMaintenance: 3,
		KindDML: 4, KindDCL: 5, KindDDL: 6,
	}
	best := KindOther
	for _, k := range kinds {
		if rank[k] > rank[best] {
			best = k
		}
	}
	return best
}

var (
	readStarters = map[string]bool{
		"SELECT": true, "SHOW": true, "EXPLAIN": true, "DESCRIBE": true,
		"DESC": true, "VALUES": true, "TABLE": true,
	}
	ddlStarters = map[string]bool{
		"CREATE": true, "ALTER": true, "DROP": true, "TRUNCATE": true,
		"RENAME": true, "COMMENT": true,
	}
	dclStarters = map[string]bool{"GRANT": true, "REVOKE": true}
	dmlStarters = map[string]bool{
		"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true,
		"REPLACE": true, "COPY": true, "LOAD": true, "CALL": true, "DO": true,
	}
	maintStarters = map[string]bool{
		"OPTIMIZE": true, "VACUUM": true, "ANALYZE": true, "REINDEX": true,
		"CLUSTER": true, "CHECK": true, "REPAIR": true, "FLUSH": true,
	}
	tclStarters = map[string]bool{
		"BEGIN": true, "START": true, "COMMIT": true, "ROLLBACK": true,
		"SAVEPOINT": true, "RELEASE": true, "SET": true, "USE": true,
	}
	cteWriteWords = map[string]bool{
		"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true,
		"CREATE": true, "DROP": true, "ALTER": true, "TRUNCATE": true,
		"RENAME": true, "GRANT": true, "REVOKE": true, "CALL": true, "DO": true,
		"COPY": true, "REPLACE": true, "OPTIMIZE": true, "ATTACH": true,
		"DETACH": true, "LOAD": true, "IMPORT": true,
	}
	// sideEffectFuncs 是「看着像查询、其实会改服务端状态」的内置函数白名单（按函数名，不含括号）。
	// 只列能确切判断的：用户自定义函数无法静态分析，改由只读连接的数据库侧只读事务兜底。
	sideEffectFuncs = map[string]string{
		"SETVAL":                  "setval() 会推进序列",
		"NEXTVAL":                 "nextval() 会推进序列",
		"SET_CONFIG":              "set_config() 会改运行参数",
		"PG_TERMINATE_BACKEND":    "pg_terminate_backend() 会终止会话",
		"PG_CANCEL_BACKEND":       "pg_cancel_backend() 会取消查询",
		"PG_RELOAD_CONF":          "pg_reload_conf() 会重载配置",
		"PG_ROTATE_LOGFILE":       "pg_rotate_logfile() 会轮转日志",
		"PG_SWITCH_WAL":           "pg_switch_wal() 会切换 WAL",
		"PG_CREATE_RESTORE_POINT": "pg_create_restore_point() 会写入恢复点",
		"PG_PROMOTE":              "pg_promote() 会提升备库",
		"PG_READ_FILE":            "pg_read_file() 会读取服务器文件",
		"PG_READ_BINARY_FILE":     "pg_read_binary_file() 会读取服务器文件",
		"PG_LS_DIR":               "pg_ls_dir() 会列举服务器目录",
		"LO_IMPORT":               "lo_import() 会写入大对象",
		"LO_EXPORT":               "lo_export() 会把大对象导出到服务器文件",
		"LO_UNLINK":               "lo_unlink() 会删除大对象",
		"LO_CREATE":               "lo_create() 会创建大对象",
		"LO_FROM_BYTEA":           "lo_from_bytea() 会创建大对象",
		"DBLINK_EXEC":             "dblink_exec() 会在远端执行写语句",
		"DBLINK_CONNECT":          "dblink_connect() 会建立外部连接",
	}
)

// sideEffectCall 检查语句里是否调用了已知有副作用的内置函数，返回说明（空表示没有）。
// 词法阶段已跳过字符串与注释，因此 'setval' 这类字符串字面量不会被误判。
func sideEffectCall(toks []string) string {
	for _, t := range toks {
		if reason, ok := sideEffectFuncs[t]; ok {
			return reason
		}
	}
	return ""
}

func analyzeStatement(toks []string) (kind string, readOnly bool, reason string, destructive bool) {
	if len(toks) == 0 {
		return KindOther, false, "", false
	}
	first := toks[0]
	switch {
	case ddlStarters[first]:
		return KindDDL, false, "DDL statement", first == "DROP" || first == "TRUNCATE"
	case dclStarters[first]:
		return KindDCL, false, "privilege statement", true
	case dmlStarters[first]:
		return KindDML, false, dmlReason(toks), (first == "UPDATE" || first == "DELETE") && !hasWord(toks, "WHERE")
	case maintStarters[first]:
		return KindMaintenance, false, "maintenance statement", first == "OPTIMIZE" || first == "VACUUM"
	case tclStarters[first]:
		return KindTCL, false, "session/transaction statement", false
	case readStarters[first]:
		if first == "EXPLAIN" {
			// EXPLAIN ANALYZE 会真正执行被分析的语句
			if hasWord(toks, "ANALYZE") {
				return KindOther, false, "EXPLAIN ANALYZE executes statement", true
			}
			return KindRead, true, "", false
		}
		// SELECT ... INTO OUTFILE / DUMPFILE 会写服务器文件；FOR UPDATE 加锁
		if hasPair(toks, "INTO", "OUTFILE") || hasPair(toks, "INTO", "DUMPFILE") {
			return KindOther, false, "SELECT INTO file", true
		}
		if hasSequence(toks, "FOR", "UPDATE") {
			return KindDML, false, "SELECT FOR UPDATE", false
		}
		// SELECT setval()/nextval()/lo_import() 等：外壳是查询，实际在改服务端状态
		if r := sideEffectCall(toks); r != "" {
			return KindDML, false, r, true
		}
		return KindRead, true, "", false
	case first == "WITH":
		for _, w := range toks {
			if cteWriteWords[w] {
				return KindDML, false, "WITH contains write statement", true
			}
		}
		if r := sideEffectCall(toks); r != "" {
			return KindDML, false, r, true
		}
		return KindRead, true, "", false
	default:
		return KindOther, false, "unrecognized statement", false
	}
}

func dmlReason(toks []string) string {
	first := toks[0]
	if (first == "UPDATE" || first == "DELETE") && !hasWord(toks, "WHERE") {
		return "unconditional " + first
	}
	return "DML statement"
}

func hasWord(toks []string, word string) bool {
	for _, t := range toks {
		if t == word {
			return true
		}
	}
	return false
}

func hasPair(toks []string, a, b string) bool {
	for i := 0; i+1 < len(toks); i++ {
		if toks[i] == a && toks[i+1] == b {
			return true
		}
	}
	return false
}

func hasSequence(toks []string, a, b string) bool {
	return hasPair(toks, a, b)
}

func classifyRisk(sqlText, dbType string, stmts [][]string, kinds []string, reason string) string {
	if len(stmts) > 1 {
		for _, k := range kinds {
			if k != KindRead {
				return RiskHigh
			}
		}
	}
	// DDL 与权限变更统一标为高风险：非生产环境也需要二次确认
	for _, k := range kinds {
		if k == KindDDL || k == KindDCL {
			return RiskHigh
		}
	}
	first := ""
	if len(stmts) > 0 && len(stmts[0]) > 0 {
		first = stmts[0][0]
	}
	if first == "DROP" || first == "TRUNCATE" || first == "GRANT" || first == "REVOKE" {
		return RiskHigh
	}
	if (first == "UPDATE" || first == "DELETE") && !hasWord(stmts[0], "WHERE") {
		return RiskHigh
	}
	if first == "ALTER" {
		// ALTER TABLE ... UPDATE/DELETE（ClickHouse mutation）或破坏性 DDL 标为高风险
		if hasWord(stmts[0], "DROP") || hasWord(stmts[0], "UPDATE") || hasWord(stmts[0], "DELETE") {
			return RiskHigh
		}
		return RiskMedium
	}
	if first == "SELECT" || first == "WITH" || first == "EXPLAIN" {
		if reason != "" {
			return RiskHigh
		}
		return RiskMedium
	}
	return RiskMedium
}

// splitStatements 轻量词法扫描：去掉注释，按分号拆分语句，只保留关键字/标识符 token。
// 字符串按方言处理反斜杠转义（MySQL/ClickHouse 支持，PG/达梦中按字面处理）。
func splitStatements(sqlText, dbType string) [][]string {
	var stmts [][]string
	var cur []string
	backslashEscapes := dbType == "mysql" || dbType == "clickhouse"
	hashComment := dbType == "mysql"
	n := len(sqlText)
	i := 0
	flush := func() {
		if len(cur) > 0 {
			stmts = append(stmts, cur)
			cur = nil
		}
	}
	for i < n {
		c := sqlText[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == ';':
			flush()
			i++
		case c == '-' && i+1 < n && sqlText[i+1] == '-':
			i += 2
			for i < n && sqlText[i] != '\n' {
				i++
			}
		case c == '#' && hashComment:
			i++
			for i < n && sqlText[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && sqlText[i+1] == '*':
			i += 2
			for i+1 < n && !(sqlText[i] == '*' && sqlText[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
		case c == '\'':
			i = skipQuoted(sqlText, i, '\'', backslashEscapes)
		case c == '"':
			// 双引号在 MySQL 可能作为字符串，在 PG/达梦作为标识符；都跳过内容
			i = skipQuoted(sqlText, i, '"', backslashEscapes)
		case c == '`':
			i = skipQuoted(sqlText, i, '`', false)
		case c == '$' && !backslashEscapes:
			if end := skipDollarQuoted(sqlText, i); end > i {
				i = end
			} else {
				i++
			}
		case isIdentStart(c):
			start := i
			i++
			for i < n && isIdentPart(sqlText[i]) {
				i++
			}
			cur = append(cur, strings.ToUpper(sqlText[start:i]))
		default:
			i++
		}
	}
	flush()
	// 去掉纯空语句；每个 stmt 保留 token 序列
	return stmts
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '$'
}

// skipQuoted 从 quote 位置开始跳过一个引号包裹的内容，返回结束后的位置。
func skipQuoted(s string, start int, quote byte, backslashEscapes bool) int {
	i := start + 1
	n := len(s)
	for i < n {
		if backslashEscapes && s[i] == '\\' && i+1 < n {
			i += 2
			continue
		}
		if s[i] == quote {
			if i+1 < n && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return n
}

// skipDollarQuoted 处理 PostgreSQL $tag$...$tag$；不是 dollar quote 时返回 0。
func skipDollarQuoted(s string, start int) int {
	n := len(s)
	j := start + 1
	for j < n && (isIdentStart(s[j]) || (s[j] >= '0' && s[j] <= '9')) {
		j++
	}
	if j >= n || s[j] != '$' {
		return 0
	}
	tag := s[start : j+1] // $tag$
	end := strings.Index(s[j+1:], tag)
	if end < 0 {
		return n
	}
	return j + 1 + end + len(tag)
}