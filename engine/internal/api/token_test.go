package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestBearerTokenAuthorizedHeader 请求头永远优先，且与是否属于无头场景无关。
func TestBearerTokenAuthorizedHeader(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/connections?token=query-token", nil)
	r.Header.Set("Authorization", "Bearer header-token")
	if got := BearerToken(r); got != "header-token" {
		t.Fatalf("应优先取 Authorization 头，实际 %q", got)
	}
	// Bearer 大小写不敏感
	r2 := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	r2.Header.Set("Authorization", "bearer  spaced-token ")
	if got := BearerToken(r2); got != "spaced-token" {
		t.Fatalf("应大小写不敏感并去掉首尾空白，实际 %q", got)
	}
}

// TestBearerTokenRejectsQueryOutsideNoHeaderScenarios 普通 JSON 接口不再接受 ?token=，
// 避免 token 进入访问日志、Referer 与浏览器历史。
func TestBearerTokenRejectsQueryOutsideNoHeaderScenarios(t *testing.T) {
	cases := []string{
		"/api/auth/me?token=leaked",
		"/api/connections?token=leaked",
		"/api/database/abc/query?token=leaked",
	}
	for _, target := range cases {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.Header.Set("Accept", "application/json")
		if got := BearerToken(r); got != "" {
			t.Fatalf("%s 不应接受 ?token=，实际返回 %q", target, got)
		}
	}
}

// TestBearerTokenAllowsQueryWhereHeaderImpossible 三类带不了请求头的场景仍要能用 ?token=。
func TestBearerTokenAllowsQueryWhereHeaderImpossible(t *testing.T) {
	// WebSocket 升级
	ws := httptest.NewRequest(http.MethodGet, "/ws/terminal/abc?token=ws-token", nil)
	ws.Header.Set("Connection", "Upgrade")
	ws.Header.Set("Upgrade", "websocket")
	if got := BearerToken(ws); got != "ws-token" {
		t.Fatalf("WebSocket 升级应接受 ?token=，实际 %q", got)
	}

	// EventSource / SSE
	es := httptest.NewRequest(http.MethodGet, "/api/batch/jobs/abc/stream?token=sse-token", nil)
	es.Header.Set("Accept", "text/event-stream")
	if got := BearerToken(es); got != "sse-token" {
		t.Fatalf("SSE 应接受 ?token=，实际 %q", got)
	}

	// <a href> 下载直链
	dl := httptest.NewRequest(http.MethodGet, "/api/ssh/abc/download?path=%2Ftmp%2Fa&token=dl-token", nil)
	if got := BearerToken(dl); got != "dl-token" {
		t.Fatalf("下载直链应接受 ?token=，实际 %q", got)
	}

	// 同名但不是下载路径的 SSH 接口不算
	other := httptest.NewRequest(http.MethodGet, "/api/ssh/abc/ls?token=no", nil)
	if got := BearerToken(other); got != "" {
		t.Fatalf("非下载路径不应接受 ?token=，实际 %q", got)
	}
}
