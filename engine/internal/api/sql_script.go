package api

import (
	"fmt"
	"io"
	"strings"

	"omni-console/engine/internal/conn"
)

/* ------------------------------------------------------------------ */
/* SQL 脚本流式切分                                                     */
/*                                                                     */
/* 转储文件动辄几百 MB，不能整份读进内存再切分。这里把切分做成"分块安全"   */
/* 的：每次吃一块文本，吐出已经完整的语句，把末尾未闭合的部分留在 carry   */
/* 里等下一块。字符串、引号标识符、注释、PG 的 $tag$ 都能跨块。           */
/* ------------------------------------------------------------------ */

// scanTail 说明文本末尾的状态，决定 carry 能不能当一条完整语句收尾。
type scanTail int

const (
	// tailComplete 末尾干净（停在语句边界或普通字符上）
	tailComplete scanTail = iota
	// tailLineComment 末尾在 "--" / "#" 行注释里：下一块接着注释，EOF 时可直接丢弃
	tailLineComment
	// tailHard 末尾在字符串 / 引号标识符 / 块注释 / $tag$ 里：EOF 还这样说明文件被截断
	tailHard
)

// scanSQLChunk 切出完整的语句，返回未闭合的尾串与末尾状态。
func scanSQLChunk(text string, typ conn.ConnType) (stmts []string, rest string, tail scanTail) {
	backslashStrings := typ == conn.TypeMySQL || typ == conn.TypeClickHouse
	hashComments := typ == conn.TypeMySQL
	stmts = make([]string, 0, 8)
	segStart := 0
	i := 0
	for i < len(text) {
		ch := text[i]
		// 行注释 --
		if ch == '-' && i+1 < len(text) && text[i+1] == '-' {
			if typ != conn.TypeMySQL || i+2 >= len(text) || isSpaceByte(text[i+2]) {
				end := strings.IndexByte(text[i:], '\n')
				if end < 0 {
					return stmts, text[segStart:], tailLineComment
				}
				i += end + 1
				continue
			}
		}
		// MySQL 的 # 行注释
		if hashComments && ch == '#' {
			end := strings.IndexByte(text[i:], '\n')
			if end < 0 {
				return stmts, text[segStart:], tailLineComment
			}
			i += end + 1
			continue
		}
		// 块注释 /* */
		if ch == '/' && i+1 < len(text) && text[i+1] == '*' {
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return stmts, text[segStart:], tailHard
			}
			i += 2 + end + 2
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			escape := backslashStrings
			if ch == '\'' && !escape && typ == conn.TypePostgres && i > 0 {
				prev := text[i-1]
				if (prev == 'E' || prev == 'e') && (i < 2 || !isIdentByte(text[i-2])) {
					escape = true
				}
			}
			end, closed := scanQuotedStrict(text, i, ch, escape)
			if !closed {
				return stmts, text[segStart:], tailHard
			}
			i = end
			continue
		}
		if ch == '$' {
			if tag, n := scanDollarTag(text, i); tag != "" {
				end := strings.Index(text[i+n:], tag)
				if end < 0 {
					return stmts, text[segStart:], tailHard
				}
				i += n + end + len(tag)
				continue
			}
		}
		if ch == ';' {
			stmt := strings.TrimSpace(text[segStart:i])
			if stmt != "" && !isOnlyComments(stmt) {
				stmts = append(stmts, stmt)
			}
			segStart = i + 1
			i++
			continue
		}
		i++
	}
	return stmts, text[segStart:], tailComplete
}

// scanQuoted 返回引号闭合后的位置（含闭合引号）。与 scanQuotedStrict 等价但保留旧签名。
func scanQuotedStrict(s string, start int, quote byte, backslash bool) (int, bool) {
	j := start + 1
	for j < len(s) {
		c := s[j]
		if backslash && c == '\\' {
			if j+1 >= len(s) {
				// 反斜杠落在块尾，转义对象还没读到：交回 carry
				return 0, false
			}
			j += 2
			continue
		}
		if c == quote {
			if j+1 < len(s) && s[j+1] == quote {
				j += 2
				continue
			}
			return j + 1, true
		}
		j++
	}
	return 0, false
}

/* ------------------------------------------------------------------ */
/* 单行 INSERT 合并                                                     */
/*                                                                     */
/* Navicat 的数据段是"一条记录一条 INSERT"，60 万行就是 60 万条语句。     */
/* 逐条 Exec 等于 60 万次往返 + 60 万次事务提交，慢得没法用。这里把连续、 */
/* 同表同列的 VALUES 元组攒起来，合成一条多值 INSERT 再下发。             */
/* 只认形态规整的语句（INSERT/REPLACE ... VALUES (...),(...)），形态不   */
/* 符合或中途换表就按原样执行，正确性优先。                              */
/* ------------------------------------------------------------------ */

// parseInsertValues 把 "INSERT INTO t (a,b) VALUES (1,'x'),(2,'y')" 拆成
// head（"INSERT INTO t (a,b) VALUES"）与若干完整元组 "(1,'x')"。
// 只有形态完全规整时才 ok=true。
func parseInsertValues(stmt string, typ conn.ConnType) (head string, tuples []string, ok bool) {
	backslash := typ == conn.TypeMySQL || typ == conn.TypeClickHouse
	trimmed := strings.TrimSpace(stmt)
	// 语句前面常带着转储文件的分节注释（"-- Records of xxx"），先剥掉再判断形态，
	// 否则每张表的第一条 INSERT 会漏出合并通道。
	for {
		if strings.HasPrefix(trimmed, "--") || (typ == conn.TypeMySQL && strings.HasPrefix(trimmed, "#")) {
			idx := strings.IndexByte(trimmed, '\n')
			if idx < 0 {
				return "", nil, false
			}
			trimmed = strings.TrimSpace(trimmed[idx+1:])
			continue
		}
		if strings.HasPrefix(trimmed, "/*") {
			idx := strings.Index(trimmed, "*/")
			if idx < 0 {
				return "", nil, false
			}
			trimmed = strings.TrimSpace(trimmed[idx+2:])
			continue
		}
		break
	}
	if len(trimmed) < 12 {
		return "", nil, false
	}
	up := strings.ToUpper(trimmed)
	if !strings.HasPrefix(up, "INSERT") && !strings.HasPrefix(up, "REPLACE") {
		return "", nil, false
	}

	// 找顶层的 VALUES 关键字，跳过引号/反引号里的内容
	valueAt := -1
	for i := 0; i < len(trimmed); {
		c := trimmed[i]
		if c == '\'' || c == '"' || c == '`' {
			end, closed := scanQuotedStrict(trimmed, i, c, backslash)
			if !closed {
				return "", nil, false
			}
			i = end
			continue
		}
		if c == '-' && i+1 < len(trimmed) && trimmed[i+1] == '-' {
			return "", nil, false
		}
		if (c == 'v' || c == 'V') && (i == 0 || isSpaceByte(trimmed[i-1])) &&
			i+6 <= len(trimmed) && strings.EqualFold(trimmed[i:i+6], "VALUES") &&
			(i+6 == len(trimmed) || isSpaceByte(trimmed[i+6]) || trimmed[i+6] == '(') {
			valueAt = i
			break
		}
		i++
	}
	if valueAt < 0 {
		return "", nil, false
	}
	head = strings.TrimSpace(trimmed[:valueAt]) + " VALUES"
	rest := strings.TrimSpace(trimmed[valueAt+6:])
	if rest == "" || rest[0] != '(' {
		return "", nil, false
	}

	// 按顶层逗号切元组
	start, j, depth := 0, 0, 0
	for j < len(rest) {
		c := rest[j]
		if c == '\'' || c == '"' || c == '`' {
			end, closed := scanQuotedStrict(rest, j, c, backslash)
			if !closed {
				return "", nil, false
			}
			j = end
			continue
		}
		switch c {
		case '(':
			depth++
			j++
		case ')':
			depth--
			if depth < 0 {
				return "", nil, false
			}
			j++
			if depth > 0 {
				continue
			}
			tuples = append(tuples, strings.TrimSpace(rest[start:j]))
			k := j
			for k < len(rest) && isSpaceByte(rest[k]) {
				k++
			}
			if k >= len(rest) {
				j = k
				start = k
				break
			}
			if rest[k] != ',' {
				return "", nil, false
			}
			k++
			for k < len(rest) && isSpaceByte(rest[k]) {
				k++
			}
			if k >= len(rest) || rest[k] != '(' {
				return "", nil, false
			}
			j = k
			start = k
		case ';':
			return "", nil, false
		default:
			j++
		}
	}
	if depth != 0 || len(tuples) == 0 {
		return "", nil, false
	}
	return head, tuples, true
}

// insertBatcher 攒连续的 INSERT 元组，凑够行数或体积就合成一条语句下发。
type insertBatcher struct {
	typ      conn.ConnType
	maxRows  int
	maxBytes int
	head     string
	tuples   []string
	stmts    int
	size     int
}

func newInsertBatcher(typ conn.ConnType, maxRows, maxBytes int) *insertBatcher {
	return &insertBatcher{typ: typ, maxRows: maxRows, maxBytes: maxBytes}
}

// Accept 并入一批元组；表/列不同则返回 false，调用方应先 Flush 再重试。
func (b *insertBatcher) Accept(head string, tuples []string) bool {
	if b.maxRows <= 0 || len(tuples) == 0 {
		return false
	}
	if b.head != "" && b.head != head {
		return false
	}
	b.head = head
	b.tuples = append(b.tuples, tuples...)
	b.stmts++
	for _, t := range tuples {
		b.size += len(t) + 2
	}
	return true
}

// Full 判断是否该冲刷（行数或体积到顶）。
func (b *insertBatcher) Full() bool {
	return len(b.tuples) >= b.maxRows || b.size >= b.maxBytes
}

// Rows / Stmts / SQL / Reset 供冲刷时取用。
func (b *insertBatcher) Rows() int { return len(b.tuples) }

// Stmts 本批合并了多少条源语句（失败计数按源语句计，不能按行数）
func (b *insertBatcher) Stmts() int { return b.stmts }

func (b *insertBatcher) SQL() string {
	return b.head + "\n" + strings.Join(b.tuples, ",")
}

func (b *insertBatcher) Reset() {
	b.head = ""
	b.tuples = b.tuples[:0]
	b.stmts = 0
	b.size = 0
}

// scriptReader 把任意 io.Reader（HTTP 请求体、字符串）流式切成语句。
// 只保留"当前这一条语句"在内存里，其余部分是固定大小的读缓冲。
type scriptReader struct {
	src   io.Reader
	typ   conn.ConnType
	carry []byte
	queue []string
	eof   bool
	buf   []byte
	max   int
}

func newScriptReader(src io.Reader, typ conn.ConnType) *scriptReader {
	return &scriptReader{
		src: src,
		typ: typ,
		buf: make([]byte, 256*1024),
		max: 256 << 20, // 单条语句上限 256MB，防止畸形文件把内存打满
	}
}

// Next 取下一条可执行语句；脚本结束时返回 io.EOF。
func (s *scriptReader) Next() (string, error) {
	for {
		if len(s.queue) > 0 {
			stmt := s.queue[0]
			s.queue = s.queue[1:]
			return stmt, nil
		}
		if s.eof {
			rem := strings.TrimSpace(string(s.carry))
			s.carry = s.carry[:0]
			if rem == "" {
				return "", io.EOF
			}
			if _, _, tail := scanSQLChunk(rem, s.typ); tail == tailHard {
				return "", fmt.Errorf("SQL 脚本在字符串或块注释中意外结束，文件可能不完整")
			}
			if isOnlyComments(rem) {
				return "", io.EOF
			}
			return rem, nil
		}
		n, err := s.src.Read(s.buf)
		if n > 0 {
			s.carry = append(s.carry, s.buf[:n]...)
			stmts, rest, _ := scanSQLChunk(string(s.carry), s.typ)
			if len(stmts) > 0 {
				s.queue = append(s.queue, stmts...)
			}
			s.carry = append(s.carry[:0], rest...)
			if len(s.carry) > s.max {
				return "", fmt.Errorf("单条 SQL 语句超过 %dMB，无法流式执行", s.max>>20)
			}
		}
		if err == io.EOF {
			s.eof = true
		} else if err != nil {
			return "", err
		}
	}
}
