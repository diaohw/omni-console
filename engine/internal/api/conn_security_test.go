package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/store"
)

func TestConnectionResponsesAreMaskedAndSecretsStayUsable(t *testing.T) {
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "api-security-test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tested *conn.ConnConfig
	svc := conn.NewService(st, func(_ context.Context, cfg *conn.ConnConfig) error {
		cp := *cfg
		tested = &cp
		return nil
	}, conn.DeriveMasterKey("api-test-master-key"))
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)

	do := func(method, path string, body any) (*httptest.ResponseRecorder, string) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}
			reader = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, reader)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr, rr.Body.String()
	}

	secrets := []string{
		"api-db-secret", "api-ssh-secret", "api-ssl-key-secret", "api-http-secret",
		"api-oauth-token", "api-oauth-client-secret", "api-sr-secret",
	}
	assertNoSecrets := func(label, body string) {
		t.Helper()
		for _, secret := range secrets {
			if strings.Contains(body, secret) {
				t.Errorf("%s leaks secret %q: %s", label, secret, body)
			}
		}
	}

	payload := map[string]any{
		"name": "api-secret-db", "type": "mysql", "host": "db.internal", "port": 3306, "user": "app",
		"password": "api-db-secret",
		"sshHost":  "jump.internal", "sshPort": 22, "sshUser": "ops", "sshPass": "api-ssh-secret",
		"ssl": map[string]any{
			"enabled": true, "mode": "verify-full", "ca": "CA-PUBLIC",
			"key": "api-ssl-key-secret", "keyName": "client.key",
		},
		"http": map[string]any{
			"enabled": true, "host": "proxy.internal", "port": 8080, "user": "tunnel",
			"password": "api-http-secret",
		},
		"extra": map[string]any{
			"oauthToken": "api-oauth-token", "oauthClientSecret": "api-oauth-client-secret",
			"schemaRegistryPass": "api-sr-secret", "plain": "keep",
		},
	}

	rr, body := do(http.MethodPost, "/api/connections", payload)
	if rr.Code != http.StatusOK {
		t.Fatalf("create status = %d body=%s", rr.Code, body)
	}
	assertNoSecrets("create response", body)
	var created conn.ConnConfig
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.ID == "" || created.SecretsSet == nil {
		t.Fatalf("create response missing id/secretsSet: %s", body)
	}
	if !created.SecretsSet.Password || !created.SecretsSet.SSHPass || !created.SecretsSet.SSLKey ||
		!created.SecretsSet.HTTPPassword || len(created.SecretsSet.Extra) != 3 {
		t.Errorf("create secretsSet = %+v", created.SecretsSet)
	}
	if created.Password != "" || created.SSHPass != "" || created.SSL == nil || created.SSL.Key != "" ||
		created.HTTP == nil || created.HTTP.Password != "" {
		t.Errorf("create response exposes a secret field: %+v", created)
	}
	if created.SSL.CA != "CA-PUBLIC" || created.HTTP.Host != "proxy.internal" || created.Extra["plain"] != "keep" {
		t.Errorf("create response dropped non-secret fields: %+v", created)
	}
	for _, k := range conn.SensitiveExtraKeys {
		if v, ok := created.Extra[k]; ok && v != "" {
			t.Errorf("create response leaks extra %q: %q", k, v)
		}
	}

	rr, body = do(http.MethodGet, "/api/connections", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", rr.Code, body)
	}
	assertNoSecrets("list response", body)
	var list []conn.ConnConfig
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 1 {
		t.Fatalf("decode list: len=%d err=%v body=%s", len(list), err, body)
	}
	if list[0].SecretsSet == nil || !list[0].SecretsSet.Password {
		t.Errorf("list should report saved secrets: %s", body)
	}

	rr, body = do(http.MethodGet, "/api/connections/"+created.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get status = %d body=%s", rr.Code, body)
	}
	assertNoSecrets("get response", body)
	var got conn.ConnConfig
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	if got.SecretsSet == nil || !got.SecretsSet.SSLKey || !got.SecretsSet.HTTPPassword || got.Password != "" {
		t.Errorf("get response not masked correctly: %s", body)
	}
	assertNoSecrets("get response", body)

	// 更新时留空密钥：响应继续脱敏，服务端已存密钥保持不变。
	update := map[string]any{
		"name": "api-secret-db-renamed", "type": "mysql", "host": "db.internal", "port": 3306, "user": "app",
		"password": "", "sshHost": "jump.internal", "sshPort": 22, "sshUser": "ops", "sshPass": "",
		"ssl":   map[string]any{"enabled": true, "mode": "verify-full", "ca": "CA-PUBLIC", "key": "", "keyName": "client.key"},
		"http":  map[string]any{"enabled": true, "host": "proxy.internal", "port": 8080, "user": "tunnel", "password": ""},
		"extra": map[string]any{"oauthToken": "", "oauthClientSecret": "", "schemaRegistryPass": "", "plain": "keep"},
	}
	rr, body = do(http.MethodPut, "/api/connections/"+created.ID, update)
	if rr.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", rr.Code, body)
	}
	assertNoSecrets("update response", body)
	var updated conn.ConnConfig
	if err := json.Unmarshal([]byte(body), &updated); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	if updated.Name != "api-secret-db-renamed" {
		t.Errorf("update not applied: %+v", updated)
	}
	if updated.SecretsSet == nil || !updated.SecretsSet.Password || len(updated.SecretsSet.Extra) != 3 {
		t.Errorf("update response should still report stored secrets: %s", body)
	}
	stored, err := svc.Get(created.ID)
	if err != nil {
		t.Fatalf("get stored: %v", err)
	}
	if stored.Password != "api-db-secret" || stored.SSHPass != "api-ssh-secret" ||
		stored.SSL.Key != "api-ssl-key-secret" || stored.HTTP.Password != "api-http-secret" ||
		stored.Extra["oauthToken"] != "api-oauth-token" ||
		stored.Extra["oauthClientSecret"] != "api-oauth-client-secret" ||
		stored.Extra["schemaRegistryPass"] != "api-sr-secret" {
		t.Errorf("empty update fields overwrote stored secrets: %+v", stored)
	}

	// 已保存连接测试：只带 ID 与空密钥，服务端复用已存密钥完成测试。
	rr, body = do(http.MethodPost, "/api/connections/test", map[string]any{
		"id": created.ID, "name": "probe", "type": "mysql", "host": "probe.internal", "port": 3306, "user": "app",
		"password": "", "sshPass": "",
		"ssl":   map[string]any{"enabled": true},
		"http":  map[string]any{"enabled": true},
		"extra": map[string]any{"oauthToken": "", "oauthClientSecret": "", "schemaRegistryPass": ""},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("test status = %d body=%s", rr.Code, body)
	}
	assertNoSecrets("test response", body)
	var testResp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(body), &testResp); err != nil || !testResp.Success {
		t.Fatalf("test response = %s err=%v", body, err)
	}
	if tested == nil {
		t.Fatal("test dispatcher was not called")
	}
	if tested.Host != "probe.internal" {
		t.Errorf("test should use submitted host, got %q", tested.Host)
	}
	if tested.Password != "api-db-secret" || tested.SSHPass != "api-ssh-secret" ||
		tested.SSL == nil || tested.SSL.Key != "api-ssl-key-secret" ||
		tested.HTTP == nil || tested.HTTP.Password != "api-http-secret" ||
		tested.Extra["oauthToken"] != "api-oauth-token" ||
		tested.Extra["oauthClientSecret"] != "api-oauth-client-secret" ||
		tested.Extra["schemaRegistryPass"] != "api-sr-secret" {
		t.Errorf("test did not reuse server-side secrets: %+v", tested)
	}
	afterTest, err := svc.Get(created.ID)
	if err != nil {
		t.Fatalf("get after test: %v", err)
	}
	if afterTest.Host != "db.internal" || afterTest.Name != "api-secret-db-renamed" || afterTest.Password != "api-db-secret" {
		t.Errorf("test persisted probe values: %+v", afterTest)
	}
}
