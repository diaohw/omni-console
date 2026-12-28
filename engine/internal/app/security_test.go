package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"omni-console/engine/internal/auth"
	"omni-console/engine/internal/config"
	"omni-console/engine/internal/store"
)

func newSecurityTestAuth(t *testing.T) *auth.Service {
	t.Helper()
	t.Setenv("OMNI_ADMIN_USER", "admin")
	t.Setenv("OMNI_ADMIN_PASSWORD", "Cluster#Init2026!")
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "app-security.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc, boot, err := auth.NewClusterService(st)
	if err != nil {
		t.Fatalf("new cluster auth: %v", err)
	}
	if !boot.Created {
		t.Fatal("expected the first admin to be created")
	}
	if err := svc.CreateUser("alice", "Alice#Pass2026", "user"); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return svc
}

func securityTestToken(t *testing.T, svc *auth.Service, username, password string) string {
	t.Helper()
	token, _, err := svc.Login(username, password)
	if err != nil {
		t.Fatalf("login %s: %v", username, err)
	}
	return token
}

func catchAllJSONMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	return mux
}

func assertJSONError(t *testing.T, rr *httptest.ResponseRecorder, wantStatus int, wantText string) {
	t.Helper()
	if rr.Code != wantStatus {
		t.Errorf("status = %d, want %d, body=%s", rr.Code, wantStatus, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("error response content-type = %q, want JSON", ct)
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Errorf("error response is not JSON: %v body=%q", err, rr.Body.String())
		return
	}
	if body.Error == "" {
		t.Errorf("error response has empty error message: %s", rr.Body.String())
	}
	if wantText != "" && !strings.Contains(body.Error, wantText) {
		t.Errorf("error = %q, want it to contain %q", body.Error, wantText)
	}
}

func TestWithAuthRBACMatrix(t *testing.T) {
	svc := newSecurityTestAuth(t)
	adminToken := securityTestToken(t, svc, "admin", "Cluster#Init2026!")
	userToken := securityTestToken(t, svc, "alice", "Alice#Pass2026")
	handler := withAuth(svc, catchAllJSONMux())

	tests := []struct {
		name   string
		method string
		path   string
		token  string
		want   int
	}{
		// 普通 user：self-service 可用。
		{"user me", http.MethodGet, "/api/auth/me", userToken, http.StatusOK},
		{"user change own password", http.MethodPost, "/api/auth/password", userToken, http.StatusOK},
		{"user logout", http.MethodPost, "/api/auth/logout", userToken, http.StatusOK},
		{"user get preferences", http.MethodGet, "/api/preferences", userToken, http.StatusOK},
		{"user put preferences", http.MethodPut, "/api/preferences", userToken, http.StatusOK},
		{"user delete preferences", http.MethodDelete, "/api/preferences", userToken, http.StatusOK},
		// 普通 user：所有管理/数据端点默认拒绝。
		{"user list connections", http.MethodGet, "/api/connections", userToken, http.StatusForbidden},
		{"user create connection", http.MethodPost, "/api/connections", userToken, http.StatusForbidden},
		{"user get connection", http.MethodGet, "/api/connections/abc", userToken, http.StatusForbidden},
		{"user update connection", http.MethodPut, "/api/connections/abc", userToken, http.StatusForbidden},
		{"user delete connection", http.MethodDelete, "/api/connections/abc", userToken, http.StatusForbidden},
		{"user test connection", http.MethodPost, "/api/connections/test", userToken, http.StatusForbidden},
		{"user groups", http.MethodGet, "/api/groups", userToken, http.StatusForbidden},
		{"user query", http.MethodPost, "/api/database/query", userToken, http.StatusForbidden},
		{"user sessions", http.MethodGet, "/api/sessions", userToken, http.StatusForbidden},
		{"user terminal", http.MethodGet, "/api/terminal/ws", userToken, http.StatusForbidden},
		{"user batch", http.MethodPost, "/api/batch-jobs", userToken, http.StatusForbidden},
		{"user rabbitmq", http.MethodGet, "/api/mq/queues", userToken, http.StatusForbidden},
		{"user mqtt", http.MethodGet, "/api/mqtt/clients", userToken, http.StatusForbidden},
		{"user rocketmq", http.MethodGet, "/api/rocketmq/clusters", userToken, http.StatusForbidden},
		{"user audits", http.MethodGet, "/api/auth/audits", userToken, http.StatusForbidden},
		{"user list users", http.MethodGet, "/api/auth/users", userToken, http.StatusForbidden},
		{"user create user", http.MethodPost, "/api/auth/users", userToken, http.StatusForbidden},
		{"user set role", http.MethodPut, "/api/auth/users/bob", userToken, http.StatusForbidden},
		{"user delete user", http.MethodDelete, "/api/auth/users/bob", userToken, http.StatusForbidden},
		{"user reset password", http.MethodPost, "/api/auth/users/bob/password", userToken, http.StatusForbidden},
		{"user settings", http.MethodGet, "/api/settings", userToken, http.StatusForbidden},
		{"user save settings", http.MethodPut, "/api/settings", userToken, http.StatusForbidden},
		{"user delete me method not allowed", http.MethodDelete, "/api/auth/me", userToken, http.StatusForbidden},
		{"user get logout method not allowed", http.MethodGet, "/api/auth/logout", userToken, http.StatusForbidden},
		{"user get password method not allowed", http.MethodGet, "/api/auth/password", userToken, http.StatusForbidden},
		{"user unknown preferences subpath", http.MethodGet, "/api/preferences/alice", userToken, http.StatusForbidden},
		{"user unknown api", http.MethodGet, "/api/anything-new", userToken, http.StatusForbidden},
		// admin：管理端点可用。
		{"admin list connections", http.MethodGet, "/api/connections", adminToken, http.StatusOK},
		{"admin test connection", http.MethodPost, "/api/connections/test", adminToken, http.StatusOK},
		{"admin query", http.MethodPost, "/api/database/query", adminToken, http.StatusOK},
		{"admin terminal", http.MethodGet, "/api/terminal/ws", adminToken, http.StatusOK},
		{"admin batch", http.MethodPost, "/api/batch-jobs", adminToken, http.StatusOK},
		{"admin audits", http.MethodGet, "/api/auth/audits", adminToken, http.StatusOK},
		{"admin users", http.MethodGet, "/api/auth/users", adminToken, http.StatusOK},
		{"admin create user", http.MethodPost, "/api/auth/users", adminToken, http.StatusOK},
		{"admin settings", http.MethodGet, "/api/settings", adminToken, http.StatusOK},
		{"admin me", http.MethodGet, "/api/auth/me", adminToken, http.StatusOK},
		{"admin preferences", http.MethodGet, "/api/preferences", adminToken, http.StatusOK},
		// 未登录/无效 token：401；公开端点放行。
		{"anonymous connections", http.MethodGet, "/api/connections", "", http.StatusUnauthorized},
		{"anonymous me", http.MethodGet, "/api/auth/me", "", http.StatusUnauthorized},
		{"invalid token", http.MethodGet, "/api/connections", "not-a-real-token", http.StatusUnauthorized},
		{"invalid token me", http.MethodGet, "/api/auth/me", "not-a-real-token", http.StatusUnauthorized},
		{"public health", http.MethodGet, "/healthz", "", http.StatusOK},
		{"public login", http.MethodPost, "/api/auth/login", "", http.StatusOK},
		{"public mode", http.MethodGet, "/api/auth/mode", "", http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code == http.StatusUnauthorized || rr.Code == http.StatusForbidden {
				assertJSONError(t, rr, rr.Code, "")
				return
			}
			if rr.Code != tc.want {
				t.Fatalf("status = %d, want %d, body=%s", rr.Code, tc.want, rr.Body.String())
			}
			if tc.want == http.StatusOK && !strings.Contains(rr.Body.String(), `"ok":true`) {
				t.Errorf("allowed request did not reach the handler: %s", rr.Body.String())
			}
		})
	}

	// 客户端声明的角色一律不被信任。
	req := httptest.NewRequest(http.MethodGet, "/api/connections?role=admin", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	req.Header.Set("X-Role", "admin")
	req.Header.Set("X-User-Role", "admin")
	req.Header.Set("X-Forwarded-Role", "admin")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	assertJSONError(t, rr, http.StatusForbidden, "")

	// 角色每次请求都从存储读取：升级立即生效，降级立即失去管理权限。
	if err := svc.SetRole("alice", "admin", "admin"); err != nil {
		t.Fatalf("promote: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("promoted user status = %d body=%s", rr.Code, rr.Body.String())
	}
	// 再降级这个被提升的账号：同一 token 立即失去管理权限（初始账户不允许被降级）
	if err := svc.SetRole("alice", "user", "admin"); err != nil {
		t.Fatalf("demote: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	assertJSONError(t, rr, http.StatusForbidden, "")
	// 初始账户仍可访问，且不能被降级
	req = httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("owner should keep admin rights, status = %d body=%s", rr.Code, rr.Body.String())
	}
	if err := svc.SetRole("admin", "user", "admin"); err == nil {
		t.Fatal("owner must not be demoted")
	}
}

func TestClusterCORSAndPreflight(t *testing.T) {
	svc := newSecurityTestAuth(t)
	handler := withCORS(withAuth(svc, catchAllJSONMux()), true, parseAllowedOrigins("https://console.example.com/"))
	// 只走 CORS + 公开端点，或走鉴权的路径。
	cases := []struct {
		name       string
		method     string
		url        string
		origin     string
		upgrade    bool
		wantStatus int
		wantACAO   string
	}{
		{"same origin public", http.MethodGet, "http://console.local/api/auth/mode", "http://console.local", false, http.StatusOK, "http://console.local"},
		{"allowed origin public", http.MethodGet, "http://console.local/api/auth/mode", "https://console.example.com", false, http.StatusOK, "https://console.example.com"},
		{"allowed origin unauthorized still echoes", http.MethodGet, "http://console.local/api/connections", "https://console.example.com", false, http.StatusUnauthorized, "https://console.example.com"},
		{"same origin preflight without token", http.MethodOptions, "http://console.local/api/connections", "http://console.local", false, http.StatusNoContent, "http://console.local"},
		{"allowed origin preflight", http.MethodOptions, "http://console.local/api/connections", "https://console.example.com", false, http.StatusNoContent, "https://console.example.com"},
		{"disallowed origin preflight", http.MethodOptions, "http://console.local/api/connections", "https://evil.example", false, http.StatusForbidden, ""},
		{"disallowed origin non-preflight passes without CORS", http.MethodGet, "http://console.local/healthz", "https://evil.example", false, http.StatusOK, ""},
		{"disallowed origin websocket rejected", http.MethodGet, "http://console.local/api/terminal/ws", "https://evil.example", true, http.StatusForbidden, ""},
		{"no origin public", http.MethodGet, "http://console.local/api/auth/mode", "", false, http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.url, nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.upgrade {
				req.Header.Set("Upgrade", "websocket")
				req.Header.Set("Connection", "Upgrade")
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body=%s", rr.Code, tc.wantStatus, rr.Body.String())
			}
			if got := rr.Header().Get("Access-Control-Allow-Origin"); got != tc.wantACAO {
				t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, tc.wantACAO)
			}
			if strings.Contains(rr.Header().Get("Access-Control-Allow-Origin"), "*") {
				t.Error("cluster CORS must never use wildcard")
			}
			if rr.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Error("CORS must not enable Allow-Credentials")
			}
			if tc.origin != "" && !strings.Contains(rr.Header().Get("Vary"), "Origin") {
				t.Error("cluster CORS response should Vary: Origin")
			}
			if tc.wantStatus == http.StatusUnauthorized || tc.wantStatus == http.StatusForbidden {
				assertJSONError(t, rr, tc.wantStatus, "")
			}
		})
	}
}

func TestStandaloneCORSAndNoAuth(t *testing.T) {
	handler := withCORS(catchAllJSONMux(), false, nil)
	req := httptest.NewRequest(http.MethodGet, "http://localhost:18000/api/connections", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("standalone unauthenticated request status = %d body=%s", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("standalone ACAO = %q, want *", rr.Header().Get("Access-Control-Allow-Origin"))
	}
	if rr.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Error("standalone CORS must not enable Allow-Credentials")
	}
	pre := httptest.NewRequest(http.MethodOptions, "http://localhost:18000/api/connections", nil)
	pre.Header.Set("Origin", "http://localhost:5173")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, pre)
	if rr.Code != http.StatusOK {
		t.Errorf("standalone preflight status = %d, want 200", rr.Code)
	}
}

func TestResolveMasterKey(t *testing.T) {
	const strong = "0123456789abcdef0123456789abcdef"
	t.Setenv("OMNI_MASTER_KEY", "")
	if _, err := resolveMasterKey(true); err == nil || !strings.Contains(err.Error(), "OMNI_MASTER_KEY") {
		t.Errorf("cluster without key: err=%v, want actionable OMNI_MASTER_KEY error", err)
	}
	if got, err := resolveMasterKey(false); err != nil || got != legacyMasterKey {
		t.Errorf("standalone without key = %q, %v; want legacy default for compatibility", got, err)
	}
	// 集群在打开存储前就失败。
	if err := RunWithOptions(&config.Config{Mode: "cluster"}, Options{DisableWeb: true}); err == nil || !strings.Contains(err.Error(), "OMNI_MASTER_KEY") {
		t.Errorf("cluster RunWithOptions without key: err=%v", err)
	}

	for _, weak := range []string{"short-key", legacyMasterKey, strings.Repeat("a", 48), strings.Repeat("ab", 20)} {
		t.Setenv("OMNI_MASTER_KEY", weak)
		err := func() error { _, e := resolveMasterKey(true); return e }()
		if err == nil {
			t.Errorf("weak cluster key %q was accepted", weak)
		} else if strings.Contains(err.Error(), weak) {
			t.Errorf("error must not echo the configured key: %v", err)
		}
	}

	t.Setenv("OMNI_MASTER_KEY", strong)
	if got, err := resolveMasterKey(true); err != nil || got != strong {
		t.Errorf("strong cluster key = %q, %v", got, err)
	}
	t.Setenv("OMNI_MASTER_KEY", "short")
	if got, err := resolveMasterKey(false); err != nil || got != "short" {
		t.Errorf("explicit standalone key must be preserved for existing deployments: %q, %v", got, err)
	}
}
