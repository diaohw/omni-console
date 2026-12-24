package api

import (
	"fmt"
	"log"
	"net/http"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// reqDB 返回本次请求实际要连的库名：显式 database 参数优先，其次连接配置里的库。
// 只用于错误归因（判断是不是「连不上这个库」），不参与执行逻辑。
func reqDB(r *http.Request, cfg *conn.ConnConfig) string {
	if cfg == nil {
		return r.URL.Query().Get("database")
	}
	if d := r.URL.Query().Get("database"); d != "" {
		return d
	}
	return cfg.Database
}

func (h *DatabaseHandler) databases(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Databases(r.Context(), cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) schemas(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Schemas(r.Context(), cfg)
	if err != nil {
		dbMetaErr(w, "schemas", reqDB(r, cfg), err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) tables(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	schema := r.URL.Query().Get("schema")
	// 表清单的「库」有两个来源：SQL 工作台把库名放在 schema 里传（MySQL/达梦/
	// ClickHouse 的库与模式同义），PostgreSQL 的库和模式是两层，显式给了 database
	// 就以它为准。Executor.Tables 的第三个参数语义是「库」。
	target := r.URL.Query().Get("database")
	if target == "" {
		target = schema
	}
	list, err := h.exec.Tables(r.Context(), cfg, target)
	if err != nil {
		dbMetaErr(w, "tables", target, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) columns(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	schema := r.URL.Query().Get("schema")
	table := r.URL.Query().Get("table")
	if table == "" {
		writeErr(w, http.StatusBadRequest, errMissingTable)
		return
	}
	list, err := h.exec.Columns(r.Context(), cfg, schema, table)
	if err != nil {
		dbMetaErr(w, "columns", reqDB(r, cfg), err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) views(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Views(r.Context(), cfg, r.URL.Query().Get("schema"))
	if err != nil {
		dbMetaErr(w, "views", reqDB(r, cfg), err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) indexes(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Indexes(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) procedures(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Procedures(r.Context(), cfg, r.URL.Query().Get("schema"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) foreignKeys(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.ForeignKeys(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) stats(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	info, err := h.exec.Stats(r.Context(), cfg)
	if err != nil {
		// 连不上目标库属于「下游不可用」，不是引擎故障：回 502 并带上可读原因，
		// 前端据此降级成概览里的一行提示，而不是把 HTTP 500 弹成错误。
		log.Printf("[stats] 连接 %s 统计失败: %v", cfg.ID, err)
		if dialect.IsConnectErr(err) {
			writeErr(w, http.StatusBadGateway, fmt.Errorf("无法连接到数据库：%w", err))
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *DatabaseHandler) checks(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Checks(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) triggers(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.Triggers(r.Context(), cfg, r.URL.Query().Get("schema"), r.URL.Query().Get("table"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *DatabaseHandler) tableDDL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	schema := r.URL.Query().Get("schema")
	table := r.URL.Query().Get("table")
	if table == "" {
		writeErr(w, http.StatusBadRequest, errMissingTable)
		return
	}
	ddl, err := h.exec.TableDDL(r.Context(), cfg, schema, table)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ddl": ddl})
}

// matviews 列出物化视图（PG）。
func (h *DatabaseHandler) matviews(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if sc := r.URL.Query().Get("schema"); sc != "" {
		cfg.Schema = sc
	}
	list, err := h.exec.MaterializedViews(r.Context(), cfg, r.URL.Query().Get("schema"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if list == nil {
		list = []dialect.TableMeta{}
	}
	writeJSON(w, http.StatusOK, list)
}

// dialects 返回各方言的能力表（按 大类 → 类型 两层组织）。
// 前端据此决定树里显示哪些节点，新增方言时无需改前端。
func (h *DatabaseHandler) dialects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, dialect.Capabilities)
}
