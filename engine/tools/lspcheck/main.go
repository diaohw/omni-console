// lspcheck 是 omni-sql-lsp 的联调小工具：用 WebSocket 走一遍
// initialize / didOpen / completion 并打印候选，改完补全逻辑时用它回归：
//
//	go run ./tools/lspcheck "ws://127.0.0.1:18000/ws/lsp/<connId>?db=<库>" "SELECT * FROM " "0,14"
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/gorilla/websocket"
)

type msg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
}

func main() {
	url := os.Args[1]
	sql := os.Args[2]
	line, char := 0, 0
	fmt.Sscanf(os.Args[3], "%d,%d", &line, &char)

	c, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		panic(err)
	}
	defer c.Close()

	send := func(m msg) { _ = c.WriteJSON(m) }
	read := func() msg {
		var m msg
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		if err := c.ReadJSON(&m); err != nil {
			panic(err)
		}
		return m
	}

	send(msg{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: map[string]any{}})
	fmt.Println("initialize ->", string(read().Result))

	send(msg{JSONRPC: "2.0", Method: "initialized", Params: map[string]any{}})
	send(msg{JSONRPC: "2.0", Method: "textDocument/didOpen", Params: map[string]any{
		"textDocument": map[string]any{"uri": "file:///q.sql", "languageId": "sql", "version": 1, "text": sql},
	}})
	send(msg{JSONRPC: "2.0", ID: 2, Method: "textDocument/completion", Params: map[string]any{
		"textDocument": map[string]any{"uri": "file:///q.sql"},
		"position":     map[string]any{"line": line, "character": char},
	}})
	var res struct {
		Items []struct {
			Label  string `json:"label"`
			Kind   int    `json:"kind"`
			Detail string `json:"detail"`
		} `json:"items"`
	}
	_ = json.Unmarshal(read().Result, &res)
	fmt.Printf("items=%d\n", len(res.Items))
	for i, it := range res.Items {
		if i >= 12 {
			break
		}
		fmt.Printf("  [%d] %-18s %s\n", it.Kind, it.Label, it.Detail)
	}
}