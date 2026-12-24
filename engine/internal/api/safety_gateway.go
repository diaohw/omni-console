package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/policy"
	"omni-console/engine/internal/store"
)

// isProductionConnection 判断连接或目标数据库是否被标记为生产环境：
//   - extra.environment = production：整个连接为生产
//   - extra.productionDatabases = "db1,db2"：仅指定数据库为生产（连接可同时包含开发/测试库）
//
// 数据库名不区分大小写。
func isProductionConnection(cfg *conn.ConnConfig) bool {
	if cfg == nil || cfg.Extra == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Extra["environment"]), "production") {
		return true
	}
	target := strings.TrimSpace(cfg.Database)
	if target == "" {
		return false
	}
	for _, raw := range strings.FieldsFunc(cfg.Extra["productionDatabases"], func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	}) {
		if strings.EqualFold(strings.TrimSpace(raw), target) {
			return true
		}
	}
	return false
}

// isProductionDatabaseParam 检查 URL 上的目标库参数（?database= / ?db=）是否命中连接的生产库清单。
func isProductionDatabaseParam(cfg *conn.ConnConfig, r *http.Request) bool {
	if cfg == nil || cfg.Extra == nil || r == nil {
		return false
	}
	for _, key := range []string{"database", "db"} {
		target := strings.TrimSpace(r.URL.Query().Get(key))
		if target == "" {
			continue
		}
		for _, raw := range strings.FieldsFunc(cfg.Extra["productionDatabases"], func(r rune) bool {
			return r == ',' || r == ';' || r == '\n'
		}) {
			if strings.EqualFold(strings.TrimSpace(raw), target) {
				return true
			}
		}
	}
	return false
}

// isMachineTokenRequest 判断是否为 MCP/API Token 等非交互式调用；
// 这类调用不享受只读临时解锁例外（设计 A2 第 3 条）。
func isMachineTokenRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Omni-Client")), "mcp") {
		return true
	}
	if strings.TrimSpace(r.Header.Get("X-Omni-Api-Token")) != "" {
		return true
	}
	if strings.TrimSpace(r.Header.Get("X-Omni-MCP")) != "" {
		return true
	}
	return false
}

func auditWriteGuardWithStore(r *http.Request, cfg *conn.ConnConfig, st store.Store, action, result, risk, reason, content string) {
	if st == nil || cfg == nil {
		return
	}
	detail := fmt.Sprintf("conn=%s(%s) db=%s schema=%s action=%s result=%s risk=%s reason=%s",
		cfg.Name, cfg.ID, cfg.Database, cfg.Schema, action, result, risk, reason)
	if content != "" {
		detail += " detail=" + truncate(strings.TrimSpace(content), 1000)
	}
	_ = st.AppendAudit(&store.AuditRecord{
		Time:   time.Now().Unix(),
		User:   auditUser(r),
		Action: "db_write_guard",
		Detail: truncate(detail, 2000),
	})
}

// enforceWriteGate 统一写入安全网关核心：
//  1. 只读连接：默认 403 READONLY_CONN，需交互式临时解锁令牌；MCP/API Token 不可解锁
//  2. 生产连接/生产库 或 高风险操作：428 CONFIRM_REQUIRED + 一次性确认令牌（绑定连接/动作/请求指纹）
//  3. 所有放行/拒绝都写审计（只记目标、动作、风险与脱敏摘要，不记请求体中的密码）
func enforceWriteGate(
	w http.ResponseWriter,
	r *http.Request,
	cfg *conn.ConnConfig,
	st store.Store,
	action, risk, reason string,
	fpContent, auditContent string,
) bool {
	if cfg == nil {
		return false
	}
	// 确认/解锁必须绑定「实际被写入的连接」：跨连接数据对比/结构同步时路径 id 是工作台当前连接，
	// 真正执行写入的是 cfg 指向的目标连接；connWithRef 会追加 #db#/#sc# 上下文后缀，这里剥掉。
	connID := strings.TrimSpace(cfg.ID)
	if i := strings.Index(connID, "#"); i > 0 {
		connID = connID[:i]
	}
	if connID == "" {
		connID = r.PathValue("id")
	}
	if i := strings.Index(connID, "#"); i > 0 {
		connID = connID[:i]
	}
	if risk == "" {
		risk = policy.RiskMedium
	}
	if cfg.ReadOnly {
		unlocked := !isMachineTokenRequest(r) && policy.ValidateUnlock(connID, r.Header.Get(policy.HeaderUnlock))
		if !unlocked {
			auditWriteGuardWithStore(r, cfg, st, action, "denied:readonly", risk, reason, auditContent)
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": errReadOnlyConn.Error(),
				"code":  "READONLY_CONN",
			})
			return true
		}
	}
	production := isProductionConnection(cfg) || isProductionDatabaseParam(cfg, r)
	if production || risk == policy.RiskHigh {
		fp := policy.Fingerprint(action, fpContent)
		token := r.Header.Get(policy.HeaderConfirm)
		// MCP/API Token 不能使用交互式确认后重放，仍需明确的一次性确认令牌
		if !policy.ConsumeConfirm(connID, fp, token) {
			challengeID, exp := policy.IssueChallenge(connID, action, fp, risk, reason)
			auditWriteGuardWithStore(r, cfg, st, action, "denied:confirm_required", risk, reason, auditContent)
			msg := "该写操作风险较高，需要二次确认"
			if production {
				msg = "生产环境写操作需要二次确认"
			}
			writeJSON(w, http.StatusPreconditionRequired, map[string]any{
				"error":       msg,
				"code":        "CONFIRM_REQUIRED",
				"production":  production,
				"challengeId": challengeID,
				"expiresAt":   exp.Unix(),
				"action":      action,
				"risk":        risk,
				"reason":      reason,
			})
			return true
		}
	}
	auditWriteGuardWithStore(r, cfg, st, action, "allowed", risk, reason, auditContent)
	return false
}

// ---- 中间件/NoSQL/SSH 统一写入网关（HTTP 中间件层兜底，新增写路由默认受保护）----

var dataPlaneServices = map[string]bool{
	"redis": true, "mongo": true, "es": true, "influxdb": true,
	"kafka": true, "rabbitmq": true, "rocketmq": true, "mqtt": true,
	"zk": true, "ssh": true,
}

// WriteSafetyMiddleware 包装数据面 API：
//   - 写方法（POST/PUT/DELETE/PATCH）进入统一策略网关，读接口白名单直接放行
//   - SQL 数据库入口由 DatabaseHandler 内部按 SQL 文本分析，不走此中间件
//   - 任何未识别的写路由默认按写操作处理（安全兜底）
func WriteSafetyMiddleware(conns *conn.Service, st store.Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		service, connID, subpath, ok := parseDataPlanePath(r.URL.Path)
		if !ok || !isDataPlaneWriteMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		// 读接口 / 本地任务控制白名单
		if isDataPlaneReadRoute(service, r.Method, subpath) {
			next.ServeHTTP(w, r)
			return
		}
		cfg, err := conns.Get(connID)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		// 目标库覆盖：?database= / ?db=（用于生产库范围判断，不改变连接 ID）
		targetDB := r.URL.Query().Get("database")
		if targetDB == "" {
			targetDB = r.URL.Query().Get("db")
		}
		if targetDB != "" && targetDB != cfg.Database {
			clone := *cfg
			clone.Database = targetDB
			cfg = &clone
		}

		body, hasBody := readBodyForGuard(r)
		action := service + "_" + sanitizeActionPath(r.Method, subpath)
		risk := policy.RiskMedium
		reason := "非查询写入操作"

		// Redis EXEC：按命令名分析；只读命令直接放行
		if service == "redis" && r.Method == http.MethodPost && subpath == "exec" {
			action = "redis_exec"
			var req struct {
				Args []string `json:"args"`
			}
			if json.Unmarshal([]byte(body), &req) == nil && len(req.Args) > 0 {
				a := policy.AnalyzeRedis(req.Args)
				if a.ReadOnly {
					next.ServeHTTP(w, r)
					return
				}
				risk = a.Risk
				if a.Reason != "" {
					reason = a.Reason
				}
			} else {
				risk = policy.RiskMedium
				reason = "redis command"
			}
		} else {
			risk, reason = classifyDataPlaneWrite(service, r.Method, subpath)
		}

		fpContent := r.Method + " " + r.URL.Path
		if r.URL.RawQuery != "" {
			fpContent += "?" + r.URL.RawQuery
		}
		if hasBody {
			fpContent += "\n" + body
		}
		// 审计只记录方法+路径（不含请求体，避免密码/密钥/消息内容落审计）
		auditContent := r.Method + " " + r.URL.Path
		if r.URL.RawQuery != "" {
			auditContent += "?" + r.URL.RawQuery
		}
		if enforceWriteGate(w, r, cfg, st, action, risk, reason, fpContent, auditContent) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isDataPlaneWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
		return true
	}
	return false
}

// parseDataPlanePath 解析 /api/<service>/<id>/<rest>。
func parseDataPlanePath(path string) (service, connID, subpath string, ok bool) {
	const prefix = "/api/"
	if !strings.HasPrefix(path, prefix) {
		return "", "", "", false
	}
	rest := strings.TrimPrefix(path, prefix)
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		return "", "", "", false
	}
	service, connID = parts[0], parts[1]
	if !dataPlaneServices[service] || connID == "" {
		return "", "", "", false
	}
	if len(parts) == 3 {
		subpath = strings.Trim(parts[2], "/")
	}
	return service, connID, subpath, true
}

// isDataPlaneReadRoute 声明所有 POST 但语义为只读/本地任务控制的接口。
// 其它 POST/PUT/DELETE 一律走写网关（新增写接口默认受保护）。
func isDataPlaneReadRoute(service, method, subpath string) bool {
	if method != http.MethodPost {
		return false
	}
	// 后台批量任务的取消/进度控制不直接写目标系统
	if strings.HasSuffix(subpath, "/cancel") {
		return true
	}
	switch service {
	case "redis":
		return subpath == "search" || subpath == "cache/clear"
	case "mongo":
		return subpath == "find" || subpath == "count"
	case "es":
		return subpath == "search" || subpath == "query"
	case "influxdb":
		return subpath == "query"
	case "rabbitmq":
		return subpath == "messages"
	case "rocketmq":
		return subpath == "messages" || subpath == "messages/query" ||
			subpath == "messages/dlq" || subpath == "messages/trace"
	}
	return false
}

// classifyDataPlaneWrite 按服务/方法/子路径给出动作风险级别；默认 medium。
func classifyDataPlaneWrite(service, method, subpath string) (risk, reason string) {
	p := strings.ToLower(subpath)
	highWords := []string{
		"delete", "drop", "purge", "truncate", "flush", "clean", "deleterecords",
		"batchdelete", "reset", "reassign", "elect", "close", "revoke", "clear",
		"shutdown", "configs", "brokerconfigs", "topicconfigs", "permissions",
		"users", "policies", "parameters", "definitions", "vhosts", "limits",
		"acls", "subjects", "recreate", "rebuild",
	}
	if method == http.MethodDelete {
		return policy.RiskHigh, "删除类操作需要确认"
	}
	for _, kw := range highWords {
		if strings.Contains(p, kw) {
			return policy.RiskHigh, "高风险管理/破坏性操作需要确认"
		}
	}
	// 发布消息/写入数据类操作：非破坏性写入
	if strings.Contains(p, "publish") || strings.Contains(p, "produce") ||
		strings.Contains(p, "write") || strings.Contains(p, "index") ||
		strings.Contains(p, "insert") || strings.Contains(p, "update") ||
		strings.Contains(p, "set") || strings.Contains(p, "expire") ||
		strings.Contains(p, "rename") || strings.Contains(p, "create") ||
		strings.Contains(p, "bucket") || strings.Contains(p, "mkdir") ||
		strings.Contains(p, "chmod") || strings.Contains(p, "upload") ||
		strings.Contains(p, "file") || strings.Contains(p, "download/to") ||
		strings.Contains(p, "element") || strings.Contains(p, "bindings") {
		return policy.RiskMedium, "写入/发布操作"
	}
	return policy.RiskMedium, "非查询写入操作"
}

func sanitizeActionPath(method, subpath string) string {
	s := strings.Trim(subpath, "/")
	if s == "" {
		s = "root"
	}
	replacer := strings.NewReplacer("/", "_", "-", "_", "{", "", "}", "")
	s = replacer.Replace(s)
	if s == "" {
		s = "root"
	}
	return strings.ToLower(method) + "_" + s
}

// readBodyForGuard 读取并还原请求体（≤1MiB），返回内容与是否包含完整 body。
func readBodyForGuard(r *http.Request) (string, bool) {
	if r.Body == nil || r.Body == http.NoBody {
		return "", false
	}
	const limit = 1 << 20
	orig := r.Body
	if r.ContentLength > limit {
		return "", false
	}
	if r.ContentLength < 0 && strings.Contains(r.URL.Path, "/upload") {
		return "", false
	}
	buf, err := io.ReadAll(io.LimitReader(orig, limit+1))
	// 始终还原请求体，保证后续 handler 正常解码
	r.Body = &replayReadCloser{Reader: io.MultiReader(bytes.NewReader(buf), orig), orig: orig}
	if err != nil || len(buf) > limit {
		return "", false
	}
	return string(buf), true
}

type replayReadCloser struct {
	io.Reader
	orig io.ReadCloser
}

func (r *replayReadCloser) Close() error { return r.orig.Close() }
