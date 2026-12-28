// Package api 提供连接管理相关的 HTTP API，供 Web 端与桌面端（经代理）调用。
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"omni-console/engine/internal/conn"
)

// Handler 连接管理 HTTP API。
type Handler struct {
	conns *conn.Service

	// 首页状态灯用的探测缓存，见 conn_health.go
	healthMu sync.Mutex
	health   map[string]connHealthEntry
}

// NewHandler 构造连接管理 Handler。
func NewHandler(conns *conn.Service) *Handler {
	return &Handler{conns: conns, health: map[string]connHealthEntry{}}
}

// Register 注册连接管理相关路由（Go 1.22 方法+路径模式）。
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/connections", h.list)
	// 注意顺序无关：Go 1.22 的路由里字面量段比 {id} 通配更具体，会优先匹配
	mux.HandleFunc("GET /api/connections/health", h.connectionsHealth)
	mux.HandleFunc("GET /api/connections/{id}", h.get)
	mux.HandleFunc("POST /api/connections", h.create)
	mux.HandleFunc("PUT /api/connections/{id}", h.update)
	mux.HandleFunc("DELETE /api/connections/{id}", h.delete)
	mux.HandleFunc("POST /api/connections/test", h.test)

	mux.HandleFunc("GET /api/groups", h.listGroups)
	mux.HandleFunc("POST /api/groups", h.createGroup)
	mux.HandleFunc("PUT /api/groups/{id}", h.updateGroup)
	mux.HandleFunc("PUT /api/groups/order", h.reorderGroups)
	mux.HandleFunc("DELETE /api/groups/{id}", h.deleteGroup)
}

func (h *Handler) list(w http.ResponseWriter, _ *http.Request) {
	list, err := h.conns.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// 任何返回给客户端的连接配置都必须是脱敏深拷贝（不含明文/密文密钥）。
	masked := make([]*conn.ConnConfig, 0, len(list))
	for _, cfg := range list {
		masked = append(masked, cfg.Masked())
	}
	writeJSON(w, http.StatusOK, masked)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg.Masked())
}

// knownConnTypes 受支持的连接类型（与前端新建连接页保持一致）。
var knownConnTypes = map[conn.ConnType]bool{
	conn.TypeMySQL: true, conn.TypePostgres: true, conn.TypeDM: true, conn.TypeClickHouse: true,
	conn.TypeRedis: true, conn.TypeMongo: true, conn.TypeES: true, conn.TypeInfluxDB: true,
	conn.TypeKafka: true, conn.TypeRabbitMQ: true, conn.TypeRocketMQ: true, conn.TypeMQTT: true,
	conn.TypeZookeeper: true, conn.TypeSSH: true,
}

// validateConnInput 校验连接的关键字段。
// 之前 create 只要 JSON 能解出来就落库，一个 `{}` 也能建出一条没有主机、
// 没有类型的空连接，首页、健康探测、各工作台都要额外处理这种脏数据。
func validateConnInput(cfg *conn.ConnConfig) error {
	if cfg == nil {
		return errors.New("请求体不能为空")
	}
	if strings.TrimSpace(cfg.Name) == "" {
		return errors.New("连接名称不能为空")
	}
	if strings.TrimSpace(string(cfg.Type)) == "" {
		return errors.New("连接类型不能为空")
	}
	if !knownConnTypes[cfg.Type] {
		return fmt.Errorf("不支持的连接类型：%s", cfg.Type)
	}
	if strings.TrimSpace(cfg.Host) == "" {
		return errors.New("主机地址不能为空")
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return fmt.Errorf("端口 %d 超出范围（0-65535）", cfg.Port)
	}
	if cfg.SSHPort < 0 || cfg.SSHPort > 65535 {
		return fmt.Errorf("SSH 端口 %d 超出范围（0-65535）", cfg.SSHPort)
	}
	return nil
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var cfg conn.ConnConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := validateConnInput(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// 新建一律由服务端分配 ID：客户端传来的 ID 会命中 Save 的 upsert 语义，
	// 等于用「新建」接口覆盖已有连接。
	cfg.ID = ""
	if err := h.conns.Save(&cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	h.forgetHealth(cfg.ID)
	writeJSON(w, http.StatusOK, cfg.Masked())
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var cfg conn.ConnConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := validateConnInput(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// 更新必须是「已存在」的连接：之前与 create 共用 Save（upsert），
	// 给一个不存在的 id 发 PUT 会凭空建出一条连接。
	if _, err := h.conns.Get(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cfg.ID = id
	if err := h.conns.Save(&cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	h.forgetHealth(cfg.ID)
	writeJSON(w, http.StatusOK, cfg.Masked())
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.conns.Delete(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	h.forgetHealth(id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) listGroups(w http.ResponseWriter, _ *http.Request) {
	groups, err := h.conns.ListGroups()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

func (h *Handler) createGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		ParentID string `json:"parentId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := h.conns.CreateGroup(req.Name, req.ParentID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (h *Handler) updateGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := h.conns.UpdateGroup(r.PathValue("id"), req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (h *Handler) reorderGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ParentID string   `json:"parentId"`
		IDs      []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.conns.ReorderGroups(req.ParentID, req.IDs); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) deleteGroup(w http.ResponseWriter, r *http.Request) {
	if err := h.conns.DeleteGroup(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) test(w http.ResponseWriter, r *http.Request) {
	var cfg conn.ConnConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.conns.Test(r.Context(), &cfg); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "连接成功",
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	// nil slice 会被序列化为 JSON null，前端直接 .length 会崩溃；统一转为空数组。
	if v != nil {
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			v = reflect.MakeSlice(rv.Type(), 0, 0).Interface()
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	// 存储层的 sql.ErrNoRows 原文（sql: no rows in result set）对用户没有任何意义，
	// 还会把内部实现细节透出去；统一转成明确的 404。
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error": "记录不存在",
			"code":  "NOT_FOUND",
		})
		return
	}
	// 语句/请求超时统一按网关超时回，附带可读原因：驱动原文是
	// "context deadline exceeded"，用户看不出是自己配的时间上限到了。
	if errors.Is(err, context.DeadlineExceeded) {
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{
			"error": "执行超时：语句超过服务端配置的时间上限（见 config.toml 的 statement_timeout_seconds）",
			"code":  "TIMEOUT",
		})
		return
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// dbMetaErr 处理「按库抓元数据」时的失败。
//
// 库名来自请求参数，连不上多半是库不存在或账号没权限；驱动原文里带着
// 用户名、主机端口和 FATAL 语句，不适合直接回给前端。这类错误统一转成
// 400 + 可读提示，原始错误只进服务端日志。
func dbMetaErr(w http.ResponseWriter, op, db string, err error) {
	if db != "" && isDBConnectErr(err) {
		log.Printf("[api] %s 连接库 %q 失败: %v", op, db, err)
		writeErr(w, http.StatusBadRequest, fmt.Errorf("无法连接到库 %q：库名可能不存在，或当前账号没有权限", db))
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}

// isDBConnectErr 判断是否为「连不上目标库」类错误（各驱动措辞不同）。
func isDBConnectErr(err error) bool {
	s := strings.ToLower(err.Error())
	for _, k := range []string{
		"does not exist",        // PG / MySQL
		"unknown database",      // MySQL
		"invalid database",      // 通用
		"invalid catalog",       // PG
		"3d000",                 // PG SQLSTATE: invalid_catalog_name
		"1049",                  // MySQL errno: unknown database
		"failed to connect",     // 各驱动
		"connection refused",    // 网络
		"no such host",          // DNS
		"database not found",    // 达梦 / ClickHouse
		"unknown catalog",       // 通用
	} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}
