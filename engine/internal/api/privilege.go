package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/store"
)

// privileges 权限管理：
//   GET  ?grantee=&host=  不带 grantee 时返回可授权的用户/角色列表
//   POST {revoke:true}    回收权限（否则授予）
func (h *DatabaseHandler) privileges(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	grantee := r.URL.Query().Get("grantee")
	if grantee == "" {
		sqlText, err := dialect.GranteesSQL(cfg.Type)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		res, err := h.exec.Query(r.Context(), cfg, sqlText, 2000)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		// MySQL 没有 host 列以外的信息，PG 第二列是 canlogin
		writeJSON(w, http.StatusOK, map[string]any{
			"grantees": dialect.ParseGrantees(cfg.Type, res.Rows),
			"grants":   []dialect.Grant{},
		})
		return
	}

	g := dialect.Grantee{Name: grantee, Host: r.URL.Query().Get("host")}
	sqlText, err := dialect.GrantsSQL(cfg.Type, g)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := h.exec.Query(r.Context(), cfg, sqlText, 500)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"grantees": []dialect.Grantee{},
		"grants":   dialect.ParseGrants(cfg.Type, res.Rows),
	})
}

// grantReq 授予/回收权限请求。
type grantReq struct {
	dialect.PrivReq
	Revoke bool `json:"revoke"`
}

// changePrivilege 按方言生成 GRANT/REVOKE 并执行。
func (h *DatabaseHandler) changePrivilege(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errors.New("只读连接，禁止修改权限"))
		return
	}
	var req grantReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Database == "" {
		req.Database = reqDBName(r, cfg)
	}
	sqlText, err := dialect.GrantSQL(cfg.Type, &req.PrivReq, req.Revoke)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.exec.Exec(r.Context(), cfg, sqlText); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if h.store != nil {
		action := "grant"
		if req.Revoke {
			action = "revoke"
		}
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: action,
			Detail: truncate(strings.TrimSpace(sqlText), 2000),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sql": sqlText,
	})
}
