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
var errMissingElementRef = errors.New("缺少 field / newField 参数")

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
	mux.HandleFunc("POST /api/redis/{id}/element", h.setElement)
	mux.HandleFunc("GET /api/redis/{id}/element", h.getElement)
	mux.HandleFunc("POST /api/redis/{id}/element/rename", h.renameElement)
	mux.HandleFunc("POST /api/redis/{id}/search", h.searchValue)
	mux.HandleFunc("POST /api/redis/{id}/cache/clear", h.clearCache)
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
	list, next, err := h.mgr.KeysPage(r.Context(), cfg, pattern, r.URL.Query().Get("type"), keysCountParam(r), keysCursorParam(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// 响应体仍是数组（旧前端照旧用），游标与「还有更多」放在头里，
	// 需要翻页的调用方读 X-Omni-Cursor 作为下一次的 ?cursor=。
	w.Header().Set("X-Omni-Cursor", strconv.FormatUint(next, 10))
	w.Header().Set("X-Omni-Has-More", strconv.FormatBool(next != 0))
	writeJSON(w, http.StatusOK, list)
}

// keysCountParam 解析 ?count=（单页键数，默认 500，上限 5000）。
func keysCountParam(r *http.Request) int {
	count := 500
	if v, err := strconv.Atoi(r.URL.Query().Get("count")); err == nil && v > 0 {
		count = v
	}
	if count > 5000 {
		count = 5000
	}
	return count
}

// keysCursorParam 解析 ?cursor=（上一页返回的 SCAN 游标，0 表示从头开始）。
func keysCursorParam(r *http.Request) uint64 {
	if v, err := strconv.ParseUint(r.URL.Query().Get("cursor"), 10, 64); err == nil {
		return v
	}
	return 0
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
	// 超大 string 值在读取侧就截断，避免几十 MB 响应把前端渲染压死；
	// offset 用于分块浏览（前端按块翻页看完整内容）。
	// 集合类改为 page/pageSize 分页，hash/set 额外用 token（上一页返回的会话令牌）。
	opt := redisx.GetOptions{MaxString: redisx.MaxStringBytes, PageSize: redisx.DefaultPageSize}
	if v, err := strconv.ParseInt(r.URL.Query().Get("maxBytes"), 10, 64); err == nil && v > 0 {
		opt.MaxString = v
	}
	if v, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64); err == nil && v > 0 {
		opt.ByteOffset = v
	}
	if v, err := strconv.ParseInt(r.URL.Query().Get("page"), 10, 64); err == nil && v > 0 {
		opt.Page = v
	}
	if v, err := strconv.ParseInt(r.URL.Query().Get("pageSize"), 10, 64); err == nil && v > 0 {
		opt.PageSize = v
	}
	if v, err := strconv.ParseUint(r.URL.Query().Get("cursor"), 10, 64); err == nil {
		opt.Cursor = v
	}
	opt.Token = r.URL.Query().Get("token")
	opt.SID = r.URL.Query().Get("sid")
	kv, err := h.mgr.Get(r.Context(), cfg, key, opt)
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

// clearCache 丢掉该连接下所有库的快照与分页会话（前端点「刷新」时调）。
func (h *RedisHandler) clearCache(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	h.mgr.ClearCache(cfg)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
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

type redisElementReq struct {
	Key    string  `json:"key"`
	Type   string  `json:"type"`
	Index  int64   `json:"index"`
	Field  string  `json:"field"`
	Member string  `json:"member"`
	Value  string  `json:"value"`
	Score  float64 `json:"score"`
}

// setElement 改集合里的单个元素（list 按下标、hash 按字段、set/zset 按成员）。
func (h *RedisHandler) setElement(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req redisElementReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Key == "" {
		writeErr(w, http.StatusBadRequest, errMissingKey)
		return
	}
	edit := redisx.ElementEdit{
		Type:   req.Type,
		Index:  req.Index,
		Field:  req.Field,
		Member: req.Member,
		Value:  req.Value,
		Score:  req.Score,
	}
	if err := h.mgr.SetElement(r.Context(), cfg, req.Key, edit); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type redisElementRenameReq struct {
	Key      string `json:"key"`
	Field    string `json:"field"`
	NewField string `json:"newField"`
}

// renameElement 给 hash 的字段改名。值的搬迁在引擎侧完成，不经过 HTTP，
// 所以单条几百 KB / 几 MB 也不会被 8 MB 的回读上限挡住。
func (h *RedisHandler) renameElement(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req redisElementRenameReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Key == "" {
		writeErr(w, http.StatusBadRequest, errMissingKey)
		return
	}
	if req.Field == "" || req.NewField == "" {
		writeErr(w, http.StatusBadRequest, errMissingElementRef)
		return
	}
	n, err := h.mgr.RenameHashField(r.Context(), cfg, req.Key, req.Field, req.NewField)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bytes": n})
}

// getElement 读集合里单个元素的完整值（列表视图里的那条是截断过的，编辑前要先回读）。
func (h *RedisHandler) getElement(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	q := r.URL.Query()
	key := q.Get("key")
	if key == "" {
		writeErr(w, http.StatusBadRequest, errMissingKey)
		return
	}
	index, _ := strconv.ParseInt(q.Get("index"), 10, 64)
	ref := redisx.ElementRef{
		Type:   q.Get("type"),
		Index:  index,
		Field:  q.Get("field"),
		Member: q.Get("member"),
	}
	val, err := h.mgr.GetElement(r.Context(), cfg, key, ref)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, val)
}

type redisSearchReq struct {
	Key     string `json:"key"`
	Keyword string `json:"keyword"`
	Limit   int    `json:"limit"`
	MaxScan int    `json:"maxScan"`
}

// searchValue 在键的值里做子串搜索（Redis 无值索引，靠扫描，带预算）。
func (h *RedisHandler) searchValue(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.cfgFor(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req redisSearchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Key == "" {
		writeErr(w, http.StatusBadRequest, errMissingKey)
		return
	}
	res, err := h.mgr.Search(r.Context(), cfg, req.Key, redisx.SearchOptions{
		Keyword: req.Keyword,
		Limit:   req.Limit,
		MaxScan: req.MaxScan,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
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
