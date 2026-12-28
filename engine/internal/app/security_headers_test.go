package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSecurityHeadersAllowSameOriginFrames 安全头必须挡住第三方嵌套，
// 但不能把自家 iframe 一起挡掉：Monaco 的 worker 扩展宿主是同源 iframe，
// frame-ancestors 'none' + XFO DENY 会让编辑器持续报 CSP 错、worker 能力降级。
func TestSecurityHeadersAllowSameOriginFrames(t *testing.T) {
	h := withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if got := rec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("X-Frame-Options 应为 SAMEORIGIN，实际 %q", got)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'self'") {
		t.Fatalf("CSP 应允许同源嵌入，实际 %q", csp)
	}
	if strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "frame-ancestors *") {
		t.Fatalf("CSP 既不能全禁、也不能放开给任意来源，实际 %q", csp)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff 丢了，实际 %q", got)
	}
}

// TestSecurityHeadersStripActorHeader 客户端自带的操作人头必须被剥掉，
// 否则审计里的操作人可以随意伪造。
func TestSecurityHeadersStripActorHeader(t *testing.T) {
	var seen string
	h := withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("X-Omni-User")
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Omni-User", "forged-admin")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if seen != "" {
		t.Fatalf("X-Omni-User 应被剥除，实际 %q", seen)
	}
}