package kafka

// Schema Registry（Confluent Schema Registry HTTP 接口）最小实现：
// 列出 subject、查看某个 subject 的 schema（按版本或 latest）、注册新版本、删除 subject。
// 地址与凭据都放在 connection.extra：schemaRegistry / schemaRegistryUser / schemaRegistryPass。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
)

// SchemaSubject 一个 subject 及其版本号。
type SchemaSubject struct {
	Subject  string `json:"subject"`
	Versions []int  `json:"versions"`
}

// SchemaVersion 某个版本的具体 schema。
type SchemaVersion struct {
	Subject    string `json:"subject"`
	Version    int    `json:"version"`
	ID         int    `json:"id"`
	SchemaType string `json:"schemaType"`
	Schema     string `json:"schema"`
}

func schemaRegistryURL(cfg *conn.ConnConfig) (string, error) {
	u := strings.TrimSpace(cfg.Extra["schemaRegistry"])
	if u == "" {
		return "", fmt.Errorf("kafka: 该连接没有配置 Schema Registry 地址（extra.schemaRegistry）")
	}
	return strings.TrimRight(u, "/"), nil
}

func (m *Manager) srRequest(ctx context.Context, cfg *conn.ConnConfig, method, path string, body io.Reader) ([]byte, error) {
	base, err := schemaRegistryURL(cfg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.schemaregistry.v1+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/vnd.schemaregistry.v1+json")
	}
	if u := strings.TrimSpace(cfg.Extra["schemaRegistryUser"]); u != "" {
		req.SetBasicAuth(u, cfg.Extra["schemaRegistryPass"])
	}
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("kafka: 访问 Schema Registry 失败：%w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("kafka: Schema Registry 返回 %d：%s", resp.StatusCode, truncateStr(string(data), 300))
	}
	return data, nil
}

// SchemaSubjects 列出所有 subject 及其版本；版本通过 /subjects/{s}/versions 逐条取。
func (m *Manager) SchemaSubjects(ctx context.Context, cfg *conn.ConnConfig) ([]SchemaSubject, error) {
	data, err := m.srRequest(ctx, cfg, http.MethodGet, "/subjects", nil)
	if err != nil {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return nil, fmt.Errorf("kafka: 解析 subject 列表失败：%w", err)
	}
	out := make([]SchemaSubject, 0, len(names))
	for _, name := range names {
		item := SchemaSubject{Subject: name}
		if raw, err := m.srRequest(ctx, cfg, http.MethodGet, "/subjects/"+url.PathEscape(name)+"/versions", nil); err == nil {
			_ = json.Unmarshal(raw, &item.Versions)
		}
		out = append(out, item)
	}
	return out, nil
}

// SchemaOf 取指定 subject 的 schema；version 为空或 "latest" 表示最新。
func (m *Manager) SchemaOf(ctx context.Context, cfg *conn.ConnConfig, subject, version string) (*SchemaVersion, error) {
	if strings.TrimSpace(subject) == "" {
		return nil, fmt.Errorf("kafka: subject 不能为空")
	}
	if version == "" {
		version = "latest"
	}
	path := "/subjects/" + url.PathEscape(subject) + "/versions/" + url.PathEscape(version)
	data, err := m.srRequest(ctx, cfg, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var out SchemaVersion
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("kafka: 解析 schema 失败：%w", err)
	}
	if out.Subject == "" {
		out.Subject = subject
	}
	if out.SchemaType == "" {
		out.SchemaType = "AVRO"
	}
	return &out, nil
}

// RegisterSchema 注册一个 schema（相同内容返回已有版本 id）。
func (m *Manager) RegisterSchema(ctx context.Context, cfg *conn.ConnConfig, subject, schemaType, schema string) (int, error) {
	if strings.TrimSpace(subject) == "" {
		return 0, fmt.Errorf("kafka: subject 不能为空")
	}
	if strings.TrimSpace(schema) == "" {
		return 0, fmt.Errorf("kafka: schema 不能为空")
	}
	if schemaType == "" {
		schemaType = "AVRO"
	}
	payload, _ := json.Marshal(map[string]string{"schema": schema, "schemaType": strings.ToUpper(schemaType)})
	data, err := m.srRequest(ctx, cfg, http.MethodPost, "/subjects/"+url.PathEscape(subject)+"/versions", strings.NewReader(string(payload)))
	if err != nil {
		return 0, err
	}
	var out struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return 0, fmt.Errorf("kafka: 解析注册结果失败：%w", err)
	}
	return out.ID, nil
}

// DeleteSubject 删除整个 subject（含所有版本）；permanent=false 是软删除。
func (m *Manager) DeleteSubject(ctx context.Context, cfg *conn.ConnConfig, subject string, permanent bool) error {
	if strings.TrimSpace(subject) == "" {
		return fmt.Errorf("kafka: subject 不能为空")
	}
	path := "/subjects/" + url.PathEscape(subject)
	if permanent {
		path += "?permanent=true"
	}
	_, err := m.srRequest(ctx, cfg, http.MethodDelete, path, nil)
	return err
}
