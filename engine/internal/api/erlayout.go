package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"omni-console/engine/internal/store"
)

// maxLayoutBytes 布局 JSON 上限：一屏几百个节点也就几十 KB，1MB 足够且能挡住误传。
const maxLayoutBytes = 1 << 20

// layoutKey 布局的存储键：同一连接下多个库的模式同名（PG）时不能互相覆盖，
// 因此把库名拼进 schema_name 列。
func layoutKey(r *http.Request, database string) string {
	schema := r.URL.Query().Get("schema")
	if database == "" {
		return schema
	}
	return database + "." + schema
}

// erLayout 读取 / 保存 / 清空 ER 图的节点布局。
//   GET    返回已保存的布局（没有则 layout 为 null）
//   PUT    body {"layout": {...}} 覆盖保存
//   DELETE 删除布局，前端回到自动网格
func (h *DatabaseHandler) erLayout(w http.ResponseWriter, r *http.Request) {
	connID := r.PathValue("id")
	cfg, err := h.conns.Get(connID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	key := layoutKey(r, cfgWithDatabase(r, cfg).Database)
	if h.store == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("当前为无存储模式，无法保存布局"))
		return
	}

	switch r.Method {
	case http.MethodGet:
		rec, err := h.store.GetERLayout(connID, key)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusOK, map[string]any{"schema": key, "layout": nil})
				return
			}
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		var layout json.RawMessage
		if json.Valid([]byte(rec.LayoutJSON)) {
			layout = json.RawMessage(rec.LayoutJSON)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"schema":    key,
			"layout":    layout,
			"updatedAt": rec.UpdatedAt,
		})

	case http.MethodPut:
		body, err := io.ReadAll(io.LimitReader(r.Body, maxLayoutBytes+1))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if len(body) > maxLayoutBytes {
			writeErr(w, http.StatusRequestEntityTooLarge, errors.New("布局数据过大（上限 1MB）"))
			return
		}
		var req struct {
			Layout json.RawMessage `json:"layout"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if len(req.Layout) == 0 || !json.Valid(req.Layout) {
			writeErr(w, http.StatusBadRequest, errors.New("layout 必须是合法 JSON"))
			return
		}
		now := time.Now().UTC()
		if err := h.store.SaveERLayout(&store.ERLayoutRecord{
			ConnID: connID, Schema: key, LayoutJSON: string(req.Layout), UpdatedAt: now,
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   now.Unix(),
			User:   auditUser(r),
			Action: "er_layout",
			Detail: truncate(strings.TrimSpace(cfg.Name+" "+key), 200),
		})
		writeJSON(w, http.StatusOK, map[string]any{"schema": key, "updatedAt": now})

	case http.MethodDelete:
		if err := h.store.DeleteERLayout(connID, key); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"schema": key, "deleted": true})

	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}
