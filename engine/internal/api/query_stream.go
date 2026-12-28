package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"omni-console/engine/internal/sqlexec"
)

// 流式查询 HTTP 接口：POST 开局 → GET 取块 → DELETE 关闭。
// 结果集不落内存，服务端持游标，前端按需增量拉取。

type streamQueryReq struct {
	SQL      string `json:"sql"`
	Database string `json:"database"`
	// Limit 累计返回行数上限，0 表示不限（引擎仍受 50 万行兜底保护）。
	Limit int `json:"limit"`
	// Chunk 首块行数，默认 500，上限 5000。
	Chunk int `json:"chunk"`
}

// registerStream 注册流式查询路由。
func (h *DatabaseHandler) registerStream(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/database/{id}/query/stream", h.streamStart)
	mux.HandleFunc("GET /api/database/{id}/query/{queryId}", h.streamFetch)
	mux.HandleFunc("DELETE /api/database/{id}/query/{queryId}", h.streamClose)
	// 兜底：部分客户端（或代理）不便发 DELETE
	mux.HandleFunc("POST /api/database/{id}/query/{queryId}/close", h.streamClose)
}

func (h *DatabaseHandler) streamStart(w http.ResponseWriter, r *http.Request) {
	owner := r.PathValue("id")
	cfg, err := h.conns.Get(owner)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}

	var req streamQueryReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if h.denyWriteSQL(w, r, targetDatabase(cfg, req.Database), "stream_query", req.SQL) {
		return
	}

	chunk, err := h.exec.StreamStart(r.Context(), cfg, owner, req.SQL, req.Limit, req.Chunk, req.Database)
	if err != nil {
		// 同一连接的分页会话有上限（每条独占一条数据库连接），超了按限流回，
		// 让前端可以提示「先关掉其它结果集」而不是当成服务端故障。
		if errors.Is(err, sqlexec.ErrTooManyStreams) {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{
				"error": err.Error(),
				"code":  "TOO_MANY_STREAMS",
			})
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, chunk)
}

func (h *DatabaseHandler) streamFetch(w http.ResponseWriter, r *http.Request) {
	max, _ := strconv.Atoi(r.URL.Query().Get("max"))
	chunk, err := h.exec.StreamFetch(r.PathValue("id"), r.PathValue("queryId"), max)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, chunk)
}

func (h *DatabaseHandler) streamClose(w http.ResponseWriter, r *http.Request) {
	// 会话已结束时视为关闭成功，前端无需区分
	_ = h.exec.StreamClose(r.PathValue("id"), r.PathValue("queryId"))
	w.WriteHeader(http.StatusNoContent)
}
