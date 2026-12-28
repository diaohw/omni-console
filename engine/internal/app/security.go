package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"omni-console/engine/internal/api"
	"omni-console/engine/internal/auth"
)

const (
	// legacyMasterKey 是旧版本未配置 OMNI_MASTER_KEY 时使用的内置值。
	// 单机模式继续沿用它派生密钥，确保既有本地数据仍可解密；集群模式禁止使用。
	legacyMasterKey = "omni-console"
	// minClusterMasterKeyBytes 集群主密钥的最小长度（字节）。
	// 32 字节 = 256 位材料；例如 `openssl rand -base64 32` 会生成 44 个字符。
	minClusterMasterKeyBytes = 32
)

// resolveMasterKey 读取 OMNI_MASTER_KEY。
//   - 集群：必须显式配置足够强的密钥，未配置/过弱都直接返回可操作错误，绝不回退默认值；
//   - 单机：未配置时沿用旧版内置值（兼容已有本地数据，由启动日志给出警告），
//     显式配置的值原样使用，不因长度不足而破坏已有部署。
func resolveMasterKey(cluster bool) (string, error) {
	raw := os.Getenv("OMNI_MASTER_KEY")
	if !cluster {
		if raw == "" {
			return legacyMasterKey, nil
		}
		return raw, nil
	}
	if raw == "" {
		return "", errors.New("集群模式必须显式配置 OMNI_MASTER_KEY（至少 32 字节的高熵密钥，可用 `openssl rand -base64 32` 生成）；不会再回退到内置默认密钥")
	}
	if err := validateClusterMasterKey(raw); err != nil {
		return "", fmt.Errorf("OMNI_MASTER_KEY 不符合集群模式要求: %w", err)
	}
	return raw, nil
}

// validateClusterMasterKey 校验集群主密钥：至少 32 字节、不是旧内置默认值、
// 不是低多样性的占位串（至少 8 种不同字符）。不做 trim：派生密钥必须与运维设置的值逐字节一致。
func validateClusterMasterKey(raw string) error {
	if !utf8.ValidString(raw) {
		return errors.New("必须是合法的 UTF-8 文本")
	}
	if len(raw) < minClusterMasterKeyBytes {
		return fmt.Errorf("长度至少 %d 字节（当前 %d 字节）", minClusterMasterKeyBytes, len(raw))
	}
	if raw == legacyMasterKey {
		return errors.New("不能使用内置默认值，请生成随机密钥")
	}
	distinct := map[rune]struct{}{}
	for _, r := range raw {
		distinct[r] = struct{}{}
	}
	if len(distinct) < 8 {
		return errors.New("熵太低（不同字符少于 8 种），请使用随机生成的密钥")
	}
	return nil
}

// isPublicPath 是集群鉴权放行的公开端点（不含 OPTIONS，预检由外层 CORS 处理）。
func isPublicPath(path string) bool {
	switch path {
	case "/healthz", "/api/auth/login", "/api/auth/mode":
		return true
	}
	return false
}

// isSelfServiceRequest 列出普通 user 在集群模式下可用的自助端点（只操作自己）。
// 其余所有 API（连接、查询/终端、会话、批量任务、审计、用户管理、设置等）一律 admin-only。
func isSelfServiceRequest(r *http.Request) bool {
	switch r.URL.Path {
	case "/api/auth/me":
		return r.Method == http.MethodGet
	case "/api/auth/logout", "/api/auth/password":
		return r.Method == http.MethodPost
	case "/api/preferences":
		switch r.Method {
		case http.MethodGet, http.MethodPut, http.MethodDelete:
			return true
		}
	}
	return false
}

// withAuth 是集群模式的集中式鉴权 + RBAC 中间件：
//   - 公开端点直接放行；
//   - 未登录（或 token 无效）→ 401 JSON；
//   - 已登录但访问非自助端点且角色不是 admin → 403 JSON（默认拒绝，新增路由自动受保护）；
//   - 预检 OPTIONS 无需 token（正常情况下已由最外层 withCORS 应答）。
//
// 角色通过 CurrentUser 从存储中的用户记录实时读取；被降级/删除的账号立即失去管理权限。
func withAuth(a *auth.Service, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		token := api.BearerToken(r)
		if token != "" {
			if user, ok := a.CurrentUser(token); ok {
				// 操作人身份只来自服务端会话，写入请求上下文供审计使用
				r = api.WithActor(r, user.Username)
				if isSelfServiceRequest(r) || user.Role == "admin" {
					next.ServeHTTP(w, r)
					return
				}
				writeErrorJSON(w, http.StatusForbidden, "需要管理员权限")
				return
			}
		}
		writeErrorJSON(w, http.StatusUnauthorized, "未授权")
	})
}

// parseAllowedOrigins 解析 OMNI_CORS_ORIGINS（逗号分隔的完整来源，如 https://console.example.com）。
func parseAllowedOrigins(raw string) map[string]bool {
	allowed := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		if o := normalizeOrigin(part); o != "" {
			allowed[o] = true
		}
	}
	return allowed
}

func normalizeOrigin(origin string) string {
	return strings.TrimRight(strings.TrimSpace(origin), "/")
}

// originAllowed 判断集群请求的 Origin 是否同源或位于显式允许列表。
// 没有 Origin（同源导航、curl、桌面 WebView 的部分请求）视为非跨域请求。
func originAllowed(r *http.Request, allowed map[string]bool) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err == nil && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return allowed[normalizeOrigin(origin)]
}

// withCORS 在最外层附加 CORS 头并应答预检。
//   - 单机模式保持原有宽松策略（*），桌面 WebView / 本地开发可直接跨域访问；
//   - 集群模式只对同源或 OMNI_CORS_ORIGINS 白名单内的来源回显 ACAO 并加 Vary: Origin，
//     不使用通配符，也不启用 Allow-Credentials（认证用 Bearer 头而非 Cookie）。
//     不在白名单内的跨域来源：预检与 WebSocket 升级直接 403，其它请求不附加任何
//     CORS 放行头（浏览器会阻止跨域读取响应），避免误伤 Host 被反向代理改写的同源部署。
//   - OPTIONS 预检在鉴权之前应答，不会因缺少 token 被 401 误拦。
func withCORS(next http.Handler, cluster bool, allowed map[string]bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cluster {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Add("Vary", "Origin")
		origin := r.Header.Get("Origin")
		if origin != "" && !originAllowed(r, allowed) {
			if r.Method == http.MethodOptions {
				writeErrorJSON(w, http.StatusForbidden, "跨域来源不被允许")
				return
			}
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				writeErrorJSON(w, http.StatusForbidden, "跨域来源不被允许")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeErrorJSON(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// withSecurityHeaders 在最外层统一补齐浏览器安全响应头，并净化入站身份头。
//
// 头策略刻意保守：只加「不影响页面渲染」的指令。完整 default-src 会连带限制
// 打包产物的内联脚本与样式，风险大于收益，故 CSP 先只收窄嵌入与对象来源。
//   - nosniff：禁止浏览器猜类型（避免上传的 JSON/文本被当成脚本执行）
//   - X-Frame-Options + frame-ancestors：禁止被第三方页面嵌套（点击劫持）。
//     取值是 SAMEORIGIN / 'self' 而不是 DENY / 'none'：Monaco 的 worker 扩展宿主
//     用同源 iframe 承载，全禁会把编辑器自身的 worker 一起拦掉（控制台持续报 CSP 错、
//     语法校验与补全降级）。第三方页面依然嵌不进来，防护目标不变。
//   - Referrer-Policy：跨站不携带当前控制台地址（里面可能带 token 参数）
//
// 同时删除客户端自带的 X-Omni-User：操作人只能由鉴权中间件从服务端会话注入，
// 任何请求都不该携带这个头。
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("X-Omni-User")
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "frame-ancestors 'self'; object-src 'none'; base-uri 'self'")
		next.ServeHTTP(w, r)
	})
}
