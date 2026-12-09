package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"omni-console/engine/internal/conn"
	redisx "omni-console/engine/internal/redis"
)

var errMissingKey = errors.New("缺少 key 参数")

// RedisHandler Redis 操作 HTTP API。
type RedisHandler struct {
	mgr   *redisx.Manager
	conns *conn.Service
}

// NewRedisHandler 构造 Redis Handler。
func NewRedisHandler(mgr *redisx.Manager, conns *conn.Service) *RedisHandler {
	return &RedisHandler{mgr: mgr, conns: conns}
}

// Register 注册 Redis 路由。
func (h *RedisHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/redis/{id}/databases", h.databases)
	mux.HandleFunc("GET /api/redis/{id}/keys", h.keys)
	mux.HandleFunc("GET /api/redis/{id}/value", h.value)
	mux.HandleFunc("POST /api/redis/{id}/exec", h.exec)
	mux.HandleFunc("DELETE /api/redis/{id}/key", h.deleteKey)
	mux.HandleFunc("POST /api/redis/{id}/expire", h.expire)
	mux.HandleFunc("POST /api/redis/{id}/set", h.setValue)
	mux.HandleFunc("GET /api/redis/{id}/size", h.size)
	mux.HandleFunc("POST /api/redis/{id}/rename", h.rename)
	mux.HandleFunc("GET /api/redis/{id}/info", h.info)
	mux.HandleFunc("GET /api/redis/{id}/detail", h.detail)
	mux.HandleFunc("GET /api/redis/{id}/slowlog", h.slowlog)
}

// cfgFor 读取连接配置；query 带 db 时返回指向该库的副本，不修改连接本身。
// 这样树上浏览非默认库时，值查看/删除/重命名等操作都落在同一个库上。
func (h *RedisHandler) cfgFor(r *http.Request) (*conn.ConnConfig, error) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	db := r.URL.Query().Get("db")
	if db == "" || db == cfg.Database {
		return cfg, nil
	}
	clone := *cfg
	clone.Database = db
	return &clone, nil
}

func (h *RedisHandler) databases(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	list, err := h.mgr.Databases(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RedisHandler) keys(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	pattern := r.URL.Query().Get("pattern")
	if pattern == "" {
		pattern = "*"
	}
	list, err := h.mgr.Keys(r.Context(), cfg, pattern, r.URL.Query().Get("type"), 500)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *RedisHandler) value(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	key := r.URL.Query().Get("key")
	if key == "" {
		writeErr(w, http.StatusBadRequest, errMissingKey)
		return
	}
	kv, err := h.mgr.Get(r.Context(), cfg, key)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, kv)
}

type redisExecReq struct {
	Args []string `json:"args"`
}

func (h *RedisHandler) exec(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req redisExecReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result, err := h.mgr.Exec(r.Context(), cfg, req.Args)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result})
}

func (h *RedisHandler) deleteKey(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	key := r.URL.Query().Get("key")
	if key == "" {
		writeErr(w, http.StatusBadRequest, errMissingKey)
		return
	}
	n, err := h.mgr.Delete(r.Context(), cfg, key)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

type redisExpireReq struct {
	Key string `json:"key"`
	TTL int64  `json:"ttl"`
}

func (h *RedisHandler) expire(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req redisExpireReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Expire(r.Context(), cfg, req.Key, req.TTL); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type redisSetReq struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

func (h *RedisHandler) setValue(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req redisSetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.SetValue(r.Context(), cfg, req.Key, req.Type, req.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RedisHandler) size(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	key := r.URL.Query().Get("key")
	n, err := h.mgr.Size(r.Context(), cfg, key)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"size": n})
}

type redisRenameReq struct {
	OldKey string `json:"oldKey"`
	NewKey string `json:"newKey"`
}

func (h *RedisHandler) rename(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req redisRenameReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.mgr.Rename(r.Context(), cfg, req.OldKey, req.NewKey); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *RedisHandler) info(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	result, err := h.mgr.Info(r.Context(), cfg, r.URL.Query().Get("section"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *RedisHandler) detail(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	key := r.URL.Query().Get("key")
	result, err := h.mgr.KeyDetail(r.Context(), cfg, key)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *RedisHandler) slowlog(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	count, _ := strconv.ParseInt(r.URL.Query().Get("count"), 10, 64)
	if count <= 0 {
		count = 10
	}
	result, err := h.mgr.SlowLog(r.Context(), cfg, count)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
