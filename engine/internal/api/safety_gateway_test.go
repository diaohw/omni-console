package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/policy"
	"omni-console/engine/internal/store"
)

func newGatewayFixture(t *testing.T) (*conn.Service, store.Store) {
	t.Helper()
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "safety-gateway.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	policy.ResetTokensForTest()
	policy.SetSharedTokenStore(st)
	t.Cleanup(func() {
		policy.SetSharedTokenStore(nil)
		policy.ResetTokensForTest()
	})
	svc := conn.NewService(st, func(context.Context, *conn.ConnConfig) error { return nil }, conn.DeriveMasterKey("safety-gateway-test"))
	return svc, st
}

func gatewayNext() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})
}

func TestMiddlewareWriteGuardRedisAndSharedTokens(t *testing.T) {
	svc, st := newGatewayFixture(t)
	cfg := &conn.ConnConfig{Name: "redis-ro", Type: conn.TypeRedis, Host: "127.0.0.1", Port: 6379, ReadOnly: true}
	if err := svc.Save(cfg); err != nil {
		t.Fatalf("save conn: %v", err)
	}
	h := WriteSafetyMiddleware(svc, st, gatewayNext())

	call := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	base := "/api/redis/" + cfg.ID

	// 只读命令直接放行，且中间件读体后请求体仍完整还原给 handler
	w := call(http.MethodPost, base+"/exec", `{"args":["GET","k"]}`, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"GET"`) {
		t.Fatalf("redis GET should pass and body be preserved, got %d %s", w.Code, w.Body.String())
	}
	// 只读连接上的写命令被 403
	w = call(http.MethodPost, base+"/exec", `{"args":["SET","k","v"]}`, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "READONLY_CONN") {
		t.Fatalf("redis SET on readonly should be 403, got %d %s", w.Code, w.Body.String())
	}
	// 读接口白名单直接放行
	for _, path := range []string{base + "/search", base + "/cache/clear"} {
		if w := call(http.MethodPost, path, `{}`, nil); w.Code != http.StatusOK {
			t.Fatalf("read route %s should pass, got %d %s", path, w.Code, w.Body.String())
		}
	}
	// 临时解锁令牌（shared store 持久化）放行
	tok, _ := policy.IssueUnlock(cfg.ID, 60*time.Second)
	w = call(http.MethodPost, base+"/exec", `{"args":["SET","k","v"]}`, map[string]string{policy.HeaderUnlock: tok})
	if w.Code != http.StatusOK {
		t.Fatalf("unlocked redis SET should pass, got %d %s", w.Code, w.Body.String())
	}
	// MCP/API Token 不享受解锁例外
	w = call(http.MethodPost, base+"/exec", `{"args":["SET","k","v"]}`, map[string]string{
		policy.HeaderUnlock: tok, "X-Omni-Client": "mcp",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("mcp token must not use unlock window, got %d %s", w.Code, w.Body.String())
	}
	policy.LockConnection(cfg.ID, "")
	w = call(http.MethodPost, base+"/exec", `{"args":["SET","k","v"]}`, map[string]string{policy.HeaderUnlock: tok})
	if w.Code != http.StatusForbidden {
		t.Fatalf("locked token should be rejected, got %d %s", w.Code, w.Body.String())
	}
}

func TestMiddlewareProductionConfirmOneTime(t *testing.T) {
	svc, st := newGatewayFixture(t)
	cfg := &conn.ConnConfig{
		Name: "redis-prod", Type: conn.TypeRedis, Host: "127.0.0.1", Port: 6379,
		Extra: map[string]string{"environment": "production"},
	}
	if err := svc.Save(cfg); err != nil {
		t.Fatalf("save conn: %v", err)
	}
	h := WriteSafetyMiddleware(svc, st, gatewayNext())
	const body = `{"key":"k","type":"string","value":"v"}`
	path := "/api/redis/" + cfg.ID + "/set"
	send := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	w := send(nil)
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("production middleware write should be 428, got %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Code        string `json:"code"`
		ChallengeID string `json:"challengeId"`
		Action      string `json:"action"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid 428 body: %v %s", err, w.Body.String())
	}
	if resp.Code != "CONFIRM_REQUIRED" || resp.ChallengeID == "" || resp.Action != "redis_post_set" {
		t.Fatalf("unexpected 428 body: %s", w.Body.String())
	}
	tok, ok := policy.ApproveChallenge(cfg.ID, resp.ChallengeID)
	if !ok {
		t.Fatal("approve challenge failed")
	}
	if w := send(map[string]string{policy.HeaderConfirm: tok}); w.Code != http.StatusOK {
		t.Fatalf("confirmed middleware write should pass, got %d %s", w.Code, w.Body.String())
	}
	// 一次性令牌重放必须再次要求确认
	if w := send(map[string]string{policy.HeaderConfirm: tok}); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("replayed confirm must be rejected, got %d", w.Code)
	}
}

func TestMiddlewareHighRiskAndReadOnlyBypassForNonWrite(t *testing.T) {
	svc, st := newGatewayFixture(t)
	cfg := &conn.ConnConfig{Name: "redis-dev", Type: conn.TypeRedis, Host: "127.0.0.1", Port: 6379}
	if err := svc.Save(cfg); err != nil {
		t.Fatalf("save conn: %v", err)
	}
	h := WriteSafetyMiddleware(svc, st, gatewayNext())
	req := httptest.NewRequest(http.MethodPost, "/api/redis/"+cfg.ID+"/exec", strings.NewReader(`{"args":["FLUSHALL"]}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("redis FLUSHALL should require confirm, got %d %s", w.Code, w.Body.String())
	}
	// 只读 GET 请求即使不在白名单也不会被拦截
	mux := http.NewServeMux()
	wrapped := WriteSafetyMiddleware(svc, st, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req2 := httptest.NewRequest(http.MethodGet, "/api/redis/"+cfg.ID+"/keys", nil)
	w2 := httptest.NewRecorder()
	_ = mux
	wrapped.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("GET read request should pass, got %d", w2.Code)
	}
}