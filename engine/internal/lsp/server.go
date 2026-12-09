// Package lsp 提供精简的 SQL Language Server。
//
// 走标准 LSP over WebSocket（JSON-RPC 2.0，LSP 3.17 的子集），当前能力：
//   - initialize / initialized / shutdown / exit 生命周期
//   - textDocument/didOpen、didChange 文本同步（全量）
//   - textDocument/completion 补全：别名作用域的列、当前库的表、模式、函数、关键字
//
// 只依赖引擎已有的 sqlexec.Executor 取元数据，按「连接 + 库」缓存，
// 因此同一个连接下多个编辑器共用一份表/列信息。
package lsp

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/sqlexec"
)

// LSP CompletionItemKind 取值（只用到这几个）
const (
	kindFunction = 3
	kindField    = 5
	kindClass    = 7 // 表 / 视图
	kindModule   = 9 // 模式
	kindKeyword  = 14
	kindSnippet  = 15
)

// InsertTextFormatSnippet LSP 片段格式：${1:name} 占位
const insertTextFormatSnippet = 2

// CompletionItem 补全项（LSP 字段子集）。
type CompletionItem struct {
	Label            string `json:"label"`
	Kind             int    `json:"kind"`
	Detail           string `json:"detail,omitempty"`
	Documentation    string `json:"documentation,omitempty"`
	InsertText       string `json:"insertText,omitempty"`
	InsertTextFormat int    `json:"insertTextFormat,omitempty"`
	SortText         string `json:"sortText,omitempty"`
}

// Server 一个连接一个实例：绑定连接 ID 与当前库，持有文档与元数据缓存。
type Server struct {
	conns  *conn.Service
	exec   *sqlexec.Executor
	connID string
	db     string

	mu    sync.Mutex
	docs  map[string]string // uri -> 全文
	write sync.Mutex

	metaMu   sync.Mutex
	tables   []dialect.TableMeta
	tablesAt time.Time
	columns  map[string][]dialect.ColumnMeta
}

// NewServer 构造 server；db 为空时用连接配置里的默认库。
func NewServer(conns *conn.Service, exec *sqlexec.Executor, connID, db string) *Server {
	return &Server{
		conns:   conns,
		exec:    exec,
		connID:  connID,
		db:      db,
		docs:    map[string]string{},
		columns: map[string][]dialect.ColumnMeta{},
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve 读循环；连接断开即返回。
func (s *Server) Serve(ws *websocket.Conn) {
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var req rpcRequest
		if err := json.Unmarshal(data, &req); err != nil {
			continue
		}
		// 通知（无 id）不需要回包
		hasID := len(req.ID) > 0 && string(req.ID) != "null"
		result, rerr, stop := s.dispatch(&req)
		if !hasID {
			if stop {
				return
			}
			continue
		}
		resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
		if rerr != nil {
			resp.Error = rerr
		} else {
			resp.Result = result
		}
		s.write.Lock()
		_ = ws.WriteJSON(resp)
		s.write.Unlock()
		if stop {
			return
		}
	}
}

func (s *Server) dispatch(req *rpcRequest) (any, *rpcError, bool) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"serverInfo": map[string]any{"name": "omni-sql-lsp", "version": "0.1.0"},
			"capabilities": map[string]any{
				"textDocumentSync": 1, // 全量同步
				"completionProvider": map[string]any{
					"triggerCharacters": []string{".", " ", "("},
					"resolveProvider":   false,
				},
			},
		}, nil, false
	case "initialized", "workspace/didChangeConfiguration":
		return nil, nil, false
	case "shutdown":
		return nil, nil, false
	case "exit":
		return nil, nil, true
	case "textDocument/didOpen", "textDocument/didChange":
		s.storeDoc(req.Params)
		return nil, nil, false
	case "textDocument/completion":
		items, err := s.completion(req.Params)
		if err != nil {
			return nil, &rpcError{Code: -32000, Message: err.Error()}, false
		}
		return map[string]any{"isIncomplete": false, "items": items}, nil, false
	}
	return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}, false
}

type textDocParams struct {
	TextDocument struct {
		URI  string `json:"uri"`
		Text string `json:"text"`
	} `json:"textDocument"`
	ContentChanges []struct {
		Text string `json:"text"`
	} `json:"contentChanges"`
}

func (s *Server) storeDoc(raw json.RawMessage) {
	var p textDocParams
	if err := json.Unmarshal(raw, &p); err != nil || p.TextDocument.URI == "" {
		return
	}
	text := p.TextDocument.Text
	if len(p.ContentChanges) > 0 {
		text = p.ContentChanges[len(p.ContentChanges)-1].Text
	}
	s.mu.Lock()
	s.docs[p.TextDocument.URI] = text
	s.mu.Unlock()
}

func (s *Server) docText(uri string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.docs[uri]
}

type completionParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position struct {
		Line      int `json:"line"`
		Character int `json:"character"`
	} `json:"position"`
}

// completion 计算补全项。文本按 UTF-16 列号截断（含中文时按 rune 近似）。
func (s *Server) completion(raw json.RawMessage) ([]CompletionItem, error) {
	var p completionParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	text := s.docText(p.TextDocument.URI)
	before := textBefore(text, p.Position.Line, p.Position.Character)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	tables, err := s.tableList(ctx)
	if err != nil {
		return nil, err
	}
	aliases := parseAliases(text, tables)

	// 1) `xxx.` / `schema.table.` → 列或表
	if tail := dottedTailRe.FindStringSubmatch(before); tail != nil {
		first := tail[1]
		second := tail[2]
		if hit, ok := aliases[strings.ToLower(first)]; ok {
			return s.columnItems(ctx, hit.Schema, hit.Name, hit.Name), nil
		}
		if s.isSchema(tables, first) {
			if second != "" {
				if t := findTable(tables, first, second); t != nil {
					return s.columnItems(ctx, t.Schema, t.Name, t.Name), nil
				}
			}
			return tableItems(filterSchema(tables, first), nil), nil
		}
		if t := findTableByName(tables, first); t != nil {
			return s.columnItems(ctx, t.Schema, t.Name, t.Name), nil
		}
	}

	schemas := distinctSchemas(tables)

	// 2) FROM / JOIN / UPDATE / INTO / TABLE 之后 → 表 + 模式
	if tablePosRe.MatchString(before) {
		items := tableItems(tables, nil)
		items = append(items, schemaItems(schemas)...)
		return items, nil
	}

	// 3) 其他位置：作用域内的列 > 表 > 模式 > 函数 > 关键字
	items := make([]CompletionItem, 0, 128)
	seen := map[string]bool{}
	for _, t := range aliases {
		for _, c := range s.columnsOf(ctx, t.Schema, t.Name) {
			if seen[c.Name] {
				continue
			}
			seen[c.Name] = true
			items = append(items, CompletionItem{
				Label:      c.Name,
				Kind:       kindField,
				Detail:     c.DataType + " · " + t.Name,
				InsertText: c.Name,
				SortText:   "0_" + c.Name,
			})
		}
	}
	items = append(items, tableItems(tables, nil)...)
	items = append(items, schemaItems(schemas)...)
	items = append(items, functionItems()...)
	items = append(items, keywordItems()...)
	return items, nil
}

// ---------------- 元数据 ----------------

func (s *Server) cfg() (*conn.ConnConfig, error) {
	cfg, err := s.conns.Get(s.connID)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// tableList 取当前库表清单，30s 内复用；DDL 后最多 30s 生效。
func (s *Server) tableList(ctx context.Context) ([]dialect.TableMeta, error) {
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	if s.tablesAt.After(time.Now().Add(-30 * time.Second)) && s.tables != nil {
		return s.tables, nil
	}
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	list, err := s.exec.Tables(ctx, cfg, s.db)
	if err != nil {
		return nil, err
	}
	s.tables = list
	s.tablesAt = time.Now()
	return list, nil
}

func (s *Server) columnsOf(ctx context.Context, schema, table string) []dialect.ColumnMeta {
	key := schema + "." + table
	s.metaMu.Lock()
	if cols, ok := s.columns[key]; ok {
		s.metaMu.Unlock()
		return cols
	}
	s.metaMu.Unlock()

	cfg, err := s.cfg()
	if err != nil {
		return nil
	}
	cols, err := s.exec.Columns(ctx, cfg, schema, table)
	if err != nil {
		return nil
	}
	s.metaMu.Lock()
	s.columns[key] = cols
	s.metaMu.Unlock()
	return cols
}

// Invalidate 清掉当前库的元数据缓存（DDL 之后由外部调用）。
func (s *Server) Invalidate() {
	s.metaMu.Lock()
	s.tablesAt = time.Time{}
	s.tables = nil
	s.columns = map[string][]dialect.ColumnMeta{}
	s.metaMu.Unlock()
}

// ---------------- 候选构造 ----------------

func (s *Server) columnItems(ctx context.Context, schema, table, label string) []CompletionItem {
	schema = schema
	cols := s.columnsOf(ctx, schema, table)
	items := make([]CompletionItem, 0, len(cols))
	for _, c := range cols {
		detail := c.DataType
		if c.PrimaryKey {
			detail += " · PK"
		}
		detail += " · " + label
		items = append(items, CompletionItem{
			Label:      c.Name,
			Kind:       kindField,
			Detail:     detail,
			InsertText: c.Name,
			SortText:   "0_" + c.Name,
		})
	}
	return items
}

func tableItems(tables []dialect.TableMeta, prefix *string) []CompletionItem {
	items := make([]CompletionItem, 0, len(tables))
	for _, t := range tables {
		kind := "表"
		if strings.EqualFold(t.Type, "view") {
			kind = "视图"
		}
		items = append(items, CompletionItem{
			Label:      t.Name,
			Kind:       kindClass,
			Detail:     kind + " · " + t.Schema,
			InsertText: t.Name,
			SortText:   "1_" + t.Name,
		})
	}
	_ = prefix
	return items
}

func schemaItems(schemas []string) []CompletionItem {
	items := make([]CompletionItem, 0, len(schemas))
	for _, sc := range schemas {
		items = append(items, CompletionItem{
			Label:            sc,
			Kind:             kindModule,
			Detail:           "模式",
			InsertText:       sc + ".",
			InsertTextFormat: 1,
			SortText:         "2_" + sc,
		})
	}
	return items
}

// ---------------- 文本解析 ----------------

var (
	dottedTailRe = regexp.MustCompile(`(?i)([\p{L}\w$"]+)\s*\.\s*([\p{L}\w$"]*)\s*\.?\s*$`)
	aliasRe      = regexp.MustCompile(`(?i)(?:from|join)\s+("?[\w$.]+"?)(?:\s+(?:as\s+)?("?[\w$]+"?))?`)
	tablePosRe   = regexp.MustCompile(`(?i)(?:from|join|update|into|table)\s+[\w$".]*$`)
)

// textBefore 返回光标之前的文本（0-based 行列，列按 rune 计）。
func textBefore(text string, line, character int) string {
	lines := strings.Split(text, "\n")
	if line < 0 || line >= len(lines) {
		return text
	}
	runes := []rune(lines[line])
	if character > len(runes) {
		character = len(runes)
	}
	if character < 0 {
		character = 0
	}
	cur := string(runes[:character])
	if line == 0 {
		return cur
	}
	return strings.Join(lines[:line], "\n") + "\n" + cur
}

// parseAliases 解析 FROM/JOIN 的表与别名；表名本身也算一个键，方便 `t.col`。
func parseAliases(text string, tables []dialect.TableMeta) map[string]dialect.TableMeta {
	out := map[string]dialect.TableMeta{}
	for _, m := range aliasRe.FindAllStringSubmatch(text, -1) {
		full := strings.ReplaceAll(m[1], `"`, "")
		parts := strings.Split(full, ".")
		name := parts[len(parts)-1]
		schema := ""
		if len(parts) > 1 {
			schema = parts[0]
		}
		var hit *dialect.TableMeta
		if schema != "" {
			hit = findTable(tables, schema, name)
		}
		if hit == nil {
			hit = findTableByName(tables, name)
		}
		if hit == nil {
			continue
		}
		out[strings.ToLower(name)] = *hit
		alias := strings.ToLower(strings.ReplaceAll(m[2], `"`, ""))
		if alias != "" && !isKeyword(alias) {
			out[alias] = *hit
		}
	}
	return out
}

func findTable(tables []dialect.TableMeta, schema, name string) *dialect.TableMeta {
	for i := range tables {
		if strings.EqualFold(tables[i].Schema, schema) && strings.EqualFold(tables[i].Name, name) {
			return &tables[i]
		}
	}
	return nil
}

func findTableByName(tables []dialect.TableMeta, name string) *dialect.TableMeta {
	for i := range tables {
		if strings.EqualFold(tables[i].Name, name) {
			return &tables[i]
		}
	}
	return nil
}

func filterSchema(tables []dialect.TableMeta, schema string) []dialect.TableMeta {
	out := make([]dialect.TableMeta, 0, len(tables))
	for _, t := range tables {
		if strings.EqualFold(t.Schema, schema) {
			out = append(out, t)
		}
	}
	return out
}

func distinctSchemas(tables []dialect.TableMeta) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 8)
	for _, t := range tables {
		if t.Schema == "" || seen[t.Schema] {
			continue
		}
		seen[t.Schema] = true
		out = append(out, t.Schema)
	}
	return out
}

func (s *Server) isSchema(tables []dialect.TableMeta, name string) bool {
	for _, sc := range distinctSchemas(tables) {
		if strings.EqualFold(sc, name) {
			return true
		}
	}
	return false
}