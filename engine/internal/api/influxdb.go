package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"omni-console/engine/internal/conn"
	influxx "omni-console/engine/internal/influxdb"
)

// maxInfluxRequestBodyBytes 限制 4 个 POST handler 的请求体大小（4 MiB）。
const maxInfluxRequestBodyBytes = 4 << 20

// InfluxDBHandler InfluxDB 2.x 操作 HTTP API。
type InfluxDBHandler struct {
	mgr   *influxx.Manager
	conns *conn.Service
}

// NewInfluxDBHandler 构造 InfluxDB Handler。
func NewInfluxDBHandler(mgr *influxx.Manager, conns *conn.Service) *InfluxDBHandler {
	return &InfluxDBHandler{mgr: mgr, conns: conns}
}

// Register 注册 InfluxDB 路由（全部位于 /api/influxdb/{id} 下）。
func (h *InfluxDBHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/influxdb/{id}/health", h.health)
	mux.HandleFunc("GET /api/influxdb/{id}/overview", h.overview)
	mux.HandleFunc("GET /api/influxdb/{id}/buckets", h.buckets)
	mux.HandleFunc("POST /api/influxdb/{id}/buckets", h.createBucket)
	mux.HandleFunc("GET /api/influxdb/{id}/measurements", h.measurements)
	mux.HandleFunc("GET /api/influxdb/{id}/schema", h.schema)
	mux.HandleFunc("POST /api/influxdb/{id}/query", h.query)
	mux.HandleFunc("POST /api/influxdb/{id}/write", h.write)
	mux.HandleFunc("POST /api/influxdb/{id}/delete", h.deletion)
}

// config 取路径上的连接配置；连接不存在时按约定返回 404。
func (h *InfluxDBHandler) config(w http.ResponseWriter, r *http.Request) (*conn.ConnConfig, bool) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return nil, false
	}
	return cfg, true
}

// writeInfluxError 把 manager 错误映射为 HTTP：参数校验（ValidationError）→ 400；
// 上游 400/403/404 原样透传，其余上游错误（含 401 与 5xx）→ 502，
// 避免上游 401 被前端误判为 Omni 登录失效；其他内部错误 → 500。
func writeInfluxError(w http.ResponseWriter, err error) {
	var ve *influxx.ValidationError
	if errors.As(err, &ve) {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var ue *influxx.UpstreamError
	if errors.As(err, &ue) {
		switch ue.Status {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound:
			writeErr(w, ue.Status, err)
		default:
			writeErr(w, http.StatusBadGateway, err)
		}
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}

// decodeInfluxJSON 在大小上限内解码 JSON 请求体；超过上限返回 413，其余解析失败返回 400。
func decodeInfluxJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxInfluxRequestBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErr(w, http.StatusRequestEntityTooLarge,
				fmt.Errorf("influxdb: request body too large (limit %d bytes)", maxInfluxRequestBodyBytes))
			return false
		}
		writeErr(w, http.StatusBadRequest, fmt.Errorf("influxdb: invalid request body: %w", err))
		return false
	}
	return true
}

func (h *InfluxDBHandler) health(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	result, err := h.mgr.Health(r.Context(), cfg)
	if err != nil {
		writeInfluxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *InfluxDBHandler) overview(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	result, err := h.mgr.Overview(r.Context(), cfg)
	if err != nil {
		writeInfluxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *InfluxDBHandler) buckets(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	list, err := h.mgr.Buckets(r.Context(), cfg)
	if err != nil {
		writeInfluxError(w, err)
		return
	}
	if list == nil {
		list = []influxx.BucketStat{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *InfluxDBHandler) createBucket(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	var req influxx.CreateBucketRequest
	if !decodeInfluxJSON(w, r, &req) {
		return
	}
	if err := h.mgr.CreateBucket(r.Context(), cfg, req); err != nil {
		writeInfluxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *InfluxDBHandler) measurements(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	list, err := h.mgr.Measurements(r.Context(), cfg, strings.TrimSpace(values.Get("bucket")))
	if err != nil {
		writeInfluxError(w, err)
		return
	}
	if list == nil {
		list = []string{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *InfluxDBHandler) schema(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	result, err := h.mgr.Schema(r.Context(), cfg, strings.TrimSpace(values.Get("bucket")), strings.TrimSpace(values.Get("measurement")))
	if err != nil {
		writeInfluxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *InfluxDBHandler) query(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	var req struct {
		Query string `json:"query"`
	}
	if !decodeInfluxJSON(w, r, &req) {
		return
	}
	result, err := h.mgr.Query(r.Context(), cfg, req.Query)
	if err != nil {
		writeInfluxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *InfluxDBHandler) write(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	var req influxx.WriteRequest
	if !decodeInfluxJSON(w, r, &req) {
		return
	}
	if err := h.mgr.Write(r.Context(), cfg, req); err != nil {
		writeInfluxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *InfluxDBHandler) deletion(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.config(w, r)
	if !ok {
		return
	}
	var req influxx.DeleteRequest
	if !decodeInfluxJSON(w, r, &req) {
		return
	}
	if err := h.mgr.Delete(r.Context(), cfg, req); err != nil {
		writeInfluxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
