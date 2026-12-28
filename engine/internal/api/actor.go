package api

import (
	"context"
	"net/http"
)

// actorCtxKey 是请求上下文里「已认证操作人」的键。
type actorCtxKey struct{}

// WithActor 把服务端已认证的用户名写入请求上下文。
// 只有鉴权中间件可以调用它：审计里的操作人必须来自服务端会话，
// 绝不能再从 X-Omni-User 之类的客户端头读取（否则操作人可被伪造）。
func WithActor(r *http.Request, username string) *http.Request {
	if r == nil || username == "" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, username))
}

// ActorFrom 返回请求的操作人。单机模式没有登录态，统一记为 local。
func ActorFrom(r *http.Request) string {
	if r != nil {
		if v, ok := r.Context().Value(actorCtxKey{}).(string); ok && v != "" {
			return v
		}
	}
	return "local"
}
