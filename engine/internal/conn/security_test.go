package conn

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"omni-console/engine/internal/store"
)

func openSecurityTestService(t *testing.T) (*Service, *store.SQLStore, *ConnConfig) {
	t.Helper()
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "conn-security-test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	captured := &ConnConfig{}
	svc := NewService(st, func(_ context.Context, cfg *ConnConfig) error {
		cp := *cfg
		if cfg.Extra != nil {
			cp.Extra = cloneStringMap(cfg.Extra)
		}
		if cfg.SSL != nil {
			s := *cfg.SSL
			cp.SSL = &s
		}
		if cfg.HTTP != nil {
			h := *cfg.HTTP
			cp.HTTP = &h
		}
		*captured = cp
		return nil
	}, DeriveMasterKey("unit-test-master-key"))
	return svc, st, captured
}

func cloneStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

const (
	dbSecret     = "db-pass-secret"
	sshSecret    = "ssh-pass-secret"
	sslKeySecret = "client-key-secret"
	httpSecret   = "http-pass-secret"
	oauthSecret  = "oauth-token-secret"
	oauthSecret2 = "oauth-client-secret"
	schemaSecret = "sr-pass-secret"
)

func seededSecretConfig() *ConnConfig {
	return &ConnConfig{
		Name:             "secret-db",
		Type:             TypeMySQL,
		Host:             "db.internal",
		Port:             3306,
		User:             "app",
		Password:         dbSecret,
		RememberPassword: true,
		SSHHost:          "jump.internal",
		SSHPort:          22,
		SSHUser:          "ops",
		SSHPass:          sshSecret,
		SSL: &SSLConfig{
			Enabled: true,
			Mode:    "verify-full",
			CA:      "CA-PUBLIC",
			Cert:    "CLIENT-CERT",
			Key:     sslKeySecret,
			KeyName: "client.key",
		},
		HTTP: &HTTPConfig{
			Enabled:  true,
			Host:     "proxy.internal",
			Port:     8080,
			User:     "tunnel",
			Password: httpSecret,
		},
		Extra: map[string]string{
			"oauthToken":         oauthSecret,
			"oauthClientSecret":  oauthSecret2,
			"schemaRegistryPass": schemaSecret,
			"plain":              "keep-me",
		},
	}
}

func TestMaskedDeepCopiesAndClearsAllSecrets(t *testing.T) {
	cfg := seededSecretConfig()
	cfg.Tags = []string{"prod"}
	cfg.Advanced = &AdvancedConfig{Charset: "utf8mb4", Keepalive: 60}

	m := cfg.Masked()
	if m == nil {
		t.Fatal("Masked returned nil")
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal masked: %v", err)
	}
	for _, secret := range []string{dbSecret, sshSecret, sslKeySecret, httpSecret, oauthSecret, oauthSecret2, schemaSecret} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("masked JSON leaks secret %q: %s", secret, raw)
		}
	}
	if m.Password != "" || m.SSHPass != "" {
		t.Errorf("masked top-level secrets not cleared: %q %q", m.Password, m.SSHPass)
	}
	if m.SSL == nil || m.SSL.Key != "" {
		t.Errorf("masked SSL.Key not cleared: %+v", m.SSL)
	}
	if m.HTTP == nil || m.HTTP.Password != "" {
		t.Errorf("masked HTTP.Password not cleared: %+v", m.HTTP)
	}
	for _, k := range SensitiveExtraKeys {
		if v, ok := m.Extra[k]; ok && v != "" {
			t.Errorf("masked extra %q not cleared: %q", k, v)
		}
	}
	if m.Extra["plain"] != "keep-me" {
		t.Errorf("non-sensitive extra should be kept, got %q", m.Extra["plain"])
	}
	if m.SSL.CA != "CA-PUBLIC" || m.SSL.Cert != "CLIENT-CERT" || m.SSL.Mode != "verify-full" {
		t.Errorf("non-secret SSL fields should be kept: %+v", m.SSL)
	}
	if m.HTTP.Host != "proxy.internal" || m.HTTP.User != "tunnel" {
		t.Errorf("non-secret HTTP fields should be kept: %+v", m.HTTP)
	}
	if m.SecretsSet == nil {
		t.Fatal("SecretsSet should describe which secrets are stored")
	}
	if !m.SecretsSet.Password || !m.SecretsSet.SSHPass || !m.SecretsSet.SSLKey || !m.SecretsSet.HTTPPassword {
		t.Errorf("SecretsSet flags missing: %+v", m.SecretsSet)
	}
	if len(m.SecretsSet.Extra) != len(SensitiveExtraKeys) {
		t.Errorf("SecretsSet.Extra = %v, want %v", m.SecretsSet.Extra, SensitiveExtraKeys)
	}

	// 深拷贝：改动脱敏副本的任何嵌套结构都不能影响原配置（含共享指针/映射）。
	m.SSL.CA = "changed"
	m.SSL.Key = "changed"
	m.HTTP.Host = "changed"
	m.Advanced.Charset = "changed"
	m.Extra["plain"] = "changed"
	m.Tags[0] = "changed"
	m.SecretsSet.Extra[0] = "changed"
	if cfg.SSL.CA != "CA-PUBLIC" || cfg.SSL.Key != sslKeySecret {
		t.Errorf("original SSL was mutated: %+v", cfg.SSL)
	}
	if cfg.HTTP.Host != "proxy.internal" {
		t.Errorf("original HTTP was mutated: %+v", cfg.HTTP)
	}
	if cfg.Advanced.Charset != "utf8mb4" {
		t.Errorf("original Advanced was mutated: %+v", cfg.Advanced)
	}
	if cfg.Extra["plain"] != "keep-me" {
		t.Errorf("original Extra map was mutated: %v", cfg.Extra)
	}
	if cfg.Tags[0] != "prod" {
		t.Errorf("original Tags was mutated: %v", cfg.Tags)
	}
	if cfg.SecretsSet != nil {
		t.Errorf("Masked must not mutate the original config: %+v", cfg.SecretsSet)
	}

	empty := (&ConnConfig{Name: "no-secrets"}).Masked()
	if empty.SecretsSet != nil {
		t.Errorf("a config without secrets should not report SecretsSet: %+v", empty.SecretsSet)
	}
	var nilCfg *ConnConfig
	if nilCfg.Masked() != nil {
		t.Error("nil config should stay nil after Masked")
	}
}

func TestSaveKeepsEmptyAndPlaceholderSecretsAndStoresCiphertext(t *testing.T) {
	svc, st, _ := openSecurityTestService(t)
	cfg := seededSecretConfig()
	if err := svc.Save(cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	if cfg.ID == "" {
		t.Fatal("save should assign an ID")
	}

	rec, err := st.GetConnection(cfg.ID)
	if err != nil {
		t.Fatalf("raw record: %v", err)
	}
	db, err := st.GetDBConnection(cfg.ID)
	if err != nil {
		t.Fatalf("raw db record: %v", err)
	}
	if db.PasswordEnc == "" || rec.SSHPassEnc == "" {
		t.Error("password / sshPass should be encrypted, not stored empty")
	}
	for _, secret := range []string{dbSecret, sslKeySecret, httpSecret} {
		if strings.Contains(db.PasswordEnc, secret) || strings.Contains(db.SSLJSON, secret) || strings.Contains(db.HTTPJSON, secret) {
			t.Errorf("raw db record contains plaintext secret %q", secret)
		}
	}
	for _, secret := range []string{sshSecret, oauthSecret, oauthSecret2, schemaSecret} {
		if strings.Contains(rec.SSHPassEnc, secret) || strings.Contains(rec.ExtraJSON, secret) || strings.Contains(rec.SSLJSON, secret) {
			t.Errorf("raw connection record contains plaintext secret %q", secret)
		}
	}
	if strings.Contains(rec.ExtraJSON, sslKeySecret) || strings.Contains(rec.ExtraJSON, httpSecret) ||
		strings.Contains(rec.ExtraJSON, dbSecret) {
		t.Errorf("extra JSON contains plaintext secret: %s", rec.ExtraJSON)
	}

	got, err := svc.Get(cfg.ID)
	if err != nil {
		t.Fatalf("get saved: %v", err)
	}
	if got.Password != dbSecret || got.SSHPass != sshSecret || got.SSL.Key != sslKeySecret ||
		got.HTTP.Password != httpSecret || got.Extra["oauthToken"] != oauthSecret ||
		got.Extra["oauthClientSecret"] != oauthSecret2 || got.Extra["schemaRegistryPass"] != schemaSecret {
		t.Errorf("decrypted connection lost secrets: %+v", got)
	}

	// 更新时提交空值 / 掩码占位符：必须沿用已存密钥，且绝不把占位符加密入库。
	update := &ConnConfig{
		ID:               cfg.ID,
		Name:             "secret-db-renamed",
		Type:             TypeMySQL,
		Host:             "db2.internal",
		Port:             3307,
		User:             "app",
		Password:         "********",
		SSHPass:          "••••••",
		RememberPassword: false,
		SSL: &SSLConfig{
			Enabled: true,
			Mode:    "verify-full",
			CA:      "CA-PUBLIC",
			Cert:    "CLIENT-CERT",
			Key:     "******",
			KeyName: "client.key",
		},
		HTTP: &HTTPConfig{
			Enabled:  true,
			Host:     "proxy.internal",
			Port:     8080,
			User:     "tunnel",
			Password: "********",
		},
		Extra: map[string]string{
			"oauthToken":         "********",
			"oauthClientSecret":  "",
			"schemaRegistryPass": "••••",
			"plain":              "keep-me",
		},
	}
	if err := svc.Save(update); err != nil {
		t.Fatalf("update with empty/placeholder secrets: %v", err)
	}
	got, err = svc.Get(cfg.ID)
	if err != nil {
		t.Fatalf("get updated: %v", err)
	}
	if got.Name != "secret-db-renamed" || got.Host != "db2.internal" || got.Port != 3307 {
		t.Errorf("non-secret fields were not updated: %+v", got)
	}
	if got.RememberPassword {
		t.Error("rememberPassword=false should be persisted")
	}
	if got.Password != dbSecret || got.SSHPass != sshSecret || got.SSL.Key != sslKeySecret ||
		got.HTTP.Password != httpSecret || got.Extra["oauthToken"] != oauthSecret ||
		got.Extra["oauthClientSecret"] != oauthSecret2 || got.Extra["schemaRegistryPass"] != schemaSecret {
		t.Errorf("empty/placeholder update overwrote saved secrets: %+v", got)
	}

	// 显式 clearSecrets 只清列出的字段，新值优先于清除标记。
	clear := &ConnConfig{
		ID:    cfg.ID,
		Name:  "secret-db-renamed",
		Type:  TypeMySQL,
		Host:  "db2.internal",
		Port:  3307,
		User:  "app",
		SSL:   &SSLConfig{Enabled: true, CA: "CA-PUBLIC"},
		HTTP:  &HTTPConfig{Enabled: true},
		Extra: map[string]string{"plain": "keep-me"},
		ClearSecrets: []string{
			"password", "sshPass", "sslKey", "httpPassword", "extra:oauthClientSecret",
		},
	}
	if err := svc.Save(clear); err != nil {
		t.Fatalf("explicit clear: %v", err)
	}
	got, err = svc.Get(cfg.ID)
	if err != nil {
		t.Fatalf("get cleared: %v", err)
	}
	if got.Password != "" || got.SSHPass != "" || got.SSL.Key != "" || got.HTTP.Password != "" {
		t.Errorf("explicitly cleared secrets still present: %+v", got)
	}
	if got.Extra["oauthClientSecret"] != "" {
		t.Errorf("explicitly cleared extra secret still present: %q", got.Extra["oauthClientSecret"])
	}
	if got.Extra["oauthToken"] != oauthSecret || got.Extra["schemaRegistryPass"] != schemaSecret {
		t.Errorf("non-cleared extra secrets should be kept: %v", got.Extra)
	}
	if got.SSL.CA != "CA-PUBLIC" || !got.HTTP.Enabled {
		t.Errorf("clearing secrets must not wipe non-secret fields: ssl=%+v http=%+v", got.SSL, got.HTTP)
	}

	replace := &ConnConfig{
		ID:           cfg.ID,
		Name:         "secret-db-renamed",
		Type:         TypeMySQL,
		Host:         "db2.internal",
		Port:         3307,
		User:         "app",
		Password:     "new-db-password",
		SSL:          &SSLConfig{Enabled: true, Mode: "verify-full", CA: "CA-PUBLIC", Key: "new-private-key"},
		HTTP:         &HTTPConfig{Enabled: true},
		Extra:        map[string]string{"oauthToken": "new-oauth-token"},
		ClearSecrets: []string{"password", "extra:oauthToken"},
	}
	if err := svc.Save(replace); err != nil {
		t.Fatalf("new value with clear flag: %v", err)
	}
	got, err = svc.Get(cfg.ID)
	if err != nil {
		t.Fatalf("get replaced: %v", err)
	}
	if got.Password != "new-db-password" || got.SSL.Key != "new-private-key" || got.Extra["oauthToken"] != "new-oauth-token" {
		t.Errorf("new secret value should win over clearSecrets: %+v", got)
	}

	// 新建连接时提交的占位符绝不能被当作密钥加密保存。
	fresh := seededSecretConfig()
	fresh.ID = ""
	fresh.Password = "********"
	fresh.SSHPass = "******"
	fresh.SSL.Key = "******"
	fresh.HTTP.Password = "******"
	fresh.Extra = map[string]string{
		"oauthToken":         "********",
		"oauthClientSecret":  "••••••",
		"schemaRegistryPass": "******",
		"plain":              "keep-me",
	}
	if err := svc.Save(fresh); err != nil {
		t.Fatalf("save fresh placeholders: %v", err)
	}
	got, err = svc.Get(fresh.ID)
	if err != nil {
		t.Fatalf("get fresh: %v", err)
	}
	if got.Password != "" || got.SSHPass != "" || got.SSL.Key != "" || got.HTTP.Password != "" {
		t.Errorf("placeholders must never be saved as secrets: %+v", got)
	}
	for _, k := range SensitiveExtraKeys {
		if got.Extra[k] != "" {
			t.Errorf("placeholder extra secret %q saved as %q", k, got.Extra[k])
		}
	}
}

func TestTestReusesSavedSecretsOnlyInMemory(t *testing.T) {
	svc, st, captured := openSecurityTestService(t)
	ctx := context.Background()
	cfg := seededSecretConfig()
	if err := svc.Save(cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	before, err := st.GetConnection(cfg.ID)
	if err != nil {
		t.Fatalf("raw before: %v", err)
	}

	probe := &ConnConfig{
		ID:       cfg.ID,
		Name:     "probe",
		Type:     TypeMySQL,
		Host:     "other-host.internal",
		Port:     3308,
		SSL:      &SSLConfig{Enabled: true},
		HTTP:     &HTTPConfig{Enabled: true},
		Extra:    map[string]string{"plain": "override"},
		Password: "",
		SSHPass:  "********",
	}
	if err := svc.Test(ctx, probe); err != nil {
		t.Fatalf("test saved connection: %v", err)
	}
	if captured.Host != "other-host.internal" || captured.Port != 3308 {
		t.Errorf("unsaved input fields should be tested as-is: %+v", captured)
	}
	if captured.Password != dbSecret || captured.SSHPass != sshSecret || captured.SSL.Key != sslKeySecret ||
		captured.HTTP.Password != httpSecret || captured.Extra["oauthToken"] != oauthSecret ||
		captured.Extra["oauthClientSecret"] != oauthSecret2 || captured.Extra["schemaRegistryPass"] != schemaSecret {
		t.Errorf("test did not reuse saved server-side secrets: %+v", captured)
	}
	if captured.Extra["plain"] != "override" {
		t.Errorf("test should use the request's non-secret extra, got %q", captured.Extra["plain"])
	}

	// 测试不能持久化任何东西：保存的地址/密钥、原始密文均未变，列表数量不变。
	after, err := st.GetConnection(cfg.ID)
	if err != nil {
		t.Fatalf("raw after: %v", err)
	}
	if after.PasswordEnc != before.PasswordEnc || after.SSHPassEnc != before.SSHPassEnc ||
		after.Host != before.Host || after.ExtraJSON != before.ExtraJSON || after.SSLJSON != before.SSLJSON {
		t.Errorf("Test modified the stored connection: before=%+v after=%+v", before, after)
	}
	stored, err := svc.Get(cfg.ID)
	if err != nil {
		t.Fatalf("get stored: %v", err)
	}
	if stored.Host != "db.internal" || stored.Password != dbSecret || stored.SSHPass != sshSecret ||
		stored.SSL.Key != sslKeySecret || stored.HTTP.Password != httpSecret ||
		stored.Extra["oauthToken"] != oauthSecret {
		t.Errorf("Test leaked probe values into stored connection: %+v", stored)
	}

	// 已保存连接 + 显式清除标记：本次测试不带上对应密钥；其它键照常复用。
	cleared := &ConnConfig{
		ID:           cfg.ID,
		Name:         "probe",
		Type:         TypeMySQL,
		Host:         "other-host.internal",
		Port:         3308,
		ClearSecrets: []string{"password", "extra:oauthClientSecret"},
	}
	if err := svc.Test(ctx, cleared); err != nil {
		t.Fatalf("test cleared: %v", err)
	}
	if captured.Password != "" || captured.Extra["oauthClientSecret"] != "" {
		t.Errorf("explicitly cleared secrets must not be reused in test: %+v", captured)
	}
	if captured.SSHPass != sshSecret || captured.Extra["oauthToken"] != oauthSecret {
		t.Errorf("unrelated saved secrets should still be reused: %+v", captured)
	}

	// 未保存的新连接：请求里的明文只用于本次内存测试，绝不写库。
	unsaved := &ConnConfig{
		ID:       "never-saved-connection",
		Name:     "unsaved",
		Type:     TypeMySQL,
		Host:     "fresh.internal",
		Port:     3306,
		Password: "unsaved-plain-password",
		Extra:    map[string]string{"oauthToken": "unsaved-oauth-token"},
	}
	if err := svc.Test(ctx, unsaved); err != nil {
		t.Fatalf("test unsaved: %v", err)
	}
	if captured.Password != "unsaved-plain-password" || captured.Extra["oauthToken"] != "unsaved-oauth-token" {
		t.Errorf("unsaved connection should be tested with the submitted values: %+v", captured)
	}
	if _, err := st.GetConnection("never-saved-connection"); err == nil {
		t.Error("Test persisted an unsaved connection")
	}
	if _, err := svc.Get("never-saved-connection"); err == nil {
		t.Error("Test created a connection record")
	}
	if list, err := svc.List(); err != nil || len(list) != 1 {
		t.Errorf("Test changed the connection list: len=%d err=%v", len(list), err)
	}
}
