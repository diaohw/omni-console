# -*- coding: utf-8 -*-
"""A：标识符引用风格进能力表。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\dialect\caps.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """	Supports Supports          `json:"supports"`
	Labels   map[string]string `json:"labels,omitempty"` // 覆盖默认节点名，如 procedure→存储过程""",
    """	Supports Supports          `json:"supports"`
	Labels   map[string]string `json:"labels,omitempty"` // 覆盖默认节点名，如 procedure→存储过程
	// Quote 标识符引用风格：backtick（`x`，MySQL） / double（"x"，PG/达梦）
	Quote string `json:"quote\"""",
    1,
)

s = s.replace(
    'Labels: map[string]string{"schema": "模式", "function": "函数"},\n\t\t},\n\t\t"mysql": {',
    'Labels: map[string]string{"schema": "模式", "function": "函数"},\n\t\t\tQuote:  "double",\n\t\t},\n\t\t"mysql": {',
    1,
)
s = s.replace(
    'Labels: map[string]string{"procedure": "存储过程"},',
    'Labels: map[string]string{"procedure": "存储过程"},\n\t\t\tQuote:  "backtick",',
    1,
)
# 达梦（第二处 schema 标签）
s = s.replace(
    'Labels: map[string]string{"schema": "模式", "function": "函数"},',
    'Labels: map[string]string{"schema": "模式", "function": "函数"},\n\t\t\tQuote:  "double",',
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
