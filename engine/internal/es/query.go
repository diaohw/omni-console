package es

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"omni-console/engine/internal/conn"
)

// Condition 一条结构化查询条件：字段 + 操作 + 值。
// 界面只让用户填这三样，DSL 由后端统一拼，避免每个人各写一套 query。
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// QueryOptions 结构化查询参数。
type QueryOptions struct {
	Index      string      `json:"index"`
	Conditions []Condition `json:"conditions"`
	Logic      string      `json:"logic"` // and（默认）/ or
	From       int         `json:"from"`
	Size       int         `json:"size"`
}

// 需要值的操作；exists 只看字段是否存在。
func opNeedsValue(op string) bool {
	switch op {
	case "exists":
		return false
	default:
		return true
	}
}

// 有些字段值是数字/布尔，直接当字符串传给 ES 也能被字段类型解析；
// 但 range 里的值统一转成数字更稳（日期除外，日期带 - 或 : 时保持原文）。
func typedValue(v string) any {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if strings.ContainsAny(s, "-:/ ") {
		return s
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n
	}
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	return s
}

// splitValues 把一个值拆成多个候选值，「等于」里写 "INFO WARN" 就是「等于 INFO 或 WARN」。
// 拆法：空格 / 逗号 / 顿号分隔；整段用双引号包住则当成一个带空格的值（"connection refused"）。
// 只拆短值：长句仍按原样精确匹配，避免把一句话误拆成整词集合。
func splitValues(v string) []string {
	s := strings.TrimSpace(v)
	if s == "" {
		return nil
	}
	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		return []string{strings.TrimSpace(strings.Trim(s, `"`))}
	}
	if len(s) > 200 {
		return []string{s}
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == ',' || r == '，' || r == '、' || r == '\t' || r == '\n'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		// 允许直接粘 SQL IN 片段：('INFO','WARN') 也能拆干净
		p = strings.TrimSpace(p)
		p = strings.Trim(p, `'"()[]`)
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) <= 1 || len(out) > 32 {
		return []string{s}
	}
	return out
}

// anyOfClause 多值时用 terms（任一命中），单值仍走 term。
func anyOfClause(field, value string) map[string]any {
	vals := splitValues(value)
	if len(vals) <= 1 {
		v := value
		if len(vals) == 1 {
			v = vals[0]
		}
		return map[string]any{"term": map[string]any{field: typedValue(v)}}
	}
	typed := make([]any, 0, len(vals))
	for _, v := range vals {
		typed = append(typed, typedValue(v))
	}
	return map[string]any{"terms": map[string]any{field: typed}}
}

func buildClause(c Condition) map[string]any {
	field := strings.TrimSpace(c.Field)
	value := strings.TrimSpace(c.Value)
	switch c.Op {
	case "eq":
		return anyOfClause(field, value)
	case "ne":
		return map[string]any{"bool": map[string]any{
			"must_not": []any{anyOfClause(field, value)},
		}}
	case "like":
		return map[string]any{"match": map[string]any{field: value}}
	case "phrase":
		return map[string]any{"match_phrase": map[string]any{field: value}}
	case "prefix":
		return map[string]any{"prefix": map[string]any{field: value}}
	case "wildcard":
		return map[string]any{"wildcard": map[string]any{field: value}}
	case "gt", "gte", "lt", "lte":
		return map[string]any{"range": map[string]any{
			field: map[string]any{c.Op: typedValue(value)},
		}}
	case "exists":
		return map[string]any{"exists": map[string]any{"field": field}}
	default:
		return map[string]any{"match": map[string]any{field: value}}
	}
}

// BuildQuery 把结构化条件拼成 ES 查询体；没有有效条件时退化为 match_all。
func BuildQuery(o QueryOptions) map[string]any {
	clauses := make([]any, 0, len(o.Conditions))
	for _, c := range o.Conditions {
		if strings.TrimSpace(c.Field) == "" {
			continue
		}
		if opNeedsValue(c.Op) && strings.TrimSpace(c.Value) == "" {
			continue
		}
		clauses = append(clauses, buildClause(c))
	}

	var q any = map[string]any{"match_all": map[string]any{}}
	switch len(clauses) {
	case 1:
		q = clauses[0]
	default:
		if len(clauses) > 1 {
			key := "must"
			if strings.EqualFold(o.Logic, "or") {
				key = "should"
			}
			b := map[string]any{key: clauses}
			if key == "should" {
				b["minimum_should_match"] = 1
			}
			q = map[string]any{"bool": b}
		}
	}

	return map[string]any{
		"query":            q,
		"from":             o.From,
		"size":             o.Size,
		"track_total_hits": true,
	}
}

// esErrorReason 从 ES 的错误响应里取出人话原因，直接抛给前端。
func esErrorReason(data []byte) string {
	var payload struct {
		Error struct {
			Reason string `json:"reason"`
			Type   string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &payload); err == nil && payload.Error.Reason != "" {
		if payload.Error.Type != "" {
			return payload.Error.Type + ": " + payload.Error.Reason
		}
		return payload.Error.Reason
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// SearchStructured 按结构化条件查询，返回原始命中结构，并回带本次生成的 DSL 便于核对。
func (m *Manager) SearchStructured(ctx context.Context, cfg *conn.ConnConfig, o QueryOptions) (map[string]any, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	if o.Size <= 0 {
		o.Size = 20
	}
	if o.Size > 500 {
		o.Size = 500
	}
	if o.From < 0 {
		o.From = 0
	}
	body := BuildQuery(o)
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	res, err := client.Search(
		client.Search.WithContext(ctx),
		client.Search.WithIndex(o.Index),
		client.Search.WithBody(bytes.NewReader(raw)),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.IsError() {
		return nil, fmt.Errorf("es: 查询失败: %s", esErrorReason(data))
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	// 把生成的查询体带回去，界面上「查看 DSL」直接用，不用自己猜后端怎么拼的
	out["_query"] = body
	return out, nil
}

// CreateIndexOptions 新建索引参数。
type CreateIndexOptions struct {
	Name     string `json:"name"`
	Shards   int    `json:"shards"`
	Replicas int    `json:"replicas"`
}

// validateIndexName 只做 ES 的硬性校验，先在前端拦一次，后端再兜一次。
func validateIndexName(name string) error {
	if name == "" {
		return fmt.Errorf("索引名不能为空")
	}
	if name != strings.ToLower(name) {
		return fmt.Errorf("索引名必须小写")
	}
	if strings.HasPrefix(name, "_") || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "+") {
		return fmt.Errorf("索引名不能以 _ - + 开头")
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
		if !ok {
			return fmt.Errorf("索引名只能包含小写字母、数字、- _ .")
		}
	}
	return nil
}

// CreateIndex 新建索引，分片与副本数来自表单。
func (m *Manager) CreateIndex(ctx context.Context, cfg *conn.ConnConfig, o CreateIndexOptions) error {
	if err := validateIndexName(o.Name); err != nil {
		return err
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	if o.Shards <= 0 {
		o.Shards = 1
	}
	if o.Replicas < 0 {
		o.Replicas = 0
	}
	body, err := json.Marshal(map[string]any{
		"settings": map[string]any{
			"number_of_shards":   o.Shards,
			"number_of_replicas": o.Replicas,
		},
	})
	if err != nil {
		return err
	}
	res, err := client.Indices.Create(
		o.Name,
		client.Indices.Create.WithContext(ctx),
		client.Indices.Create.WithBody(bytes.NewReader(body)),
	)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() {
		data, _ := io.ReadAll(res.Body)
		return fmt.Errorf("es: 创建索引失败: %s", esErrorReason(data))
	}
	return nil
}

// DeleteDocs 批量删除文档（_bulk），返回成功删除的条数。
func (m *Manager) DeleteDocs(ctx context.Context, cfg *conn.ConnConfig, index string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return 0, err
	}
	var buf strings.Builder
	for _, id := range ids {
		action, _ := json.Marshal(map[string]any{"delete": map[string]any{"_index": index, "_id": id}})
		buf.Write(action)
		buf.WriteByte('\n')
	}
	res, err := client.Bulk(
		strings.NewReader(buf.String()),
		client.Bulk.WithContext(ctx),
		client.Bulk.WithRefresh("true"),
	)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return 0, err
	}
	if res.IsError() {
		return 0, fmt.Errorf("es: 批量删除失败: %s", esErrorReason(data))
	}
	var payload struct {
		Items []map[string]struct {
			Status int `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return 0, err
	}
	done := 0
	for _, item := range payload.Items {
		for _, v := range item {
			if v.Status >= 200 && v.Status < 300 {
				done++
			}
		}
	}
	return done, nil
}
