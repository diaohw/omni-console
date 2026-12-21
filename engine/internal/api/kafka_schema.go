package api

import (
	"encoding/json"
	"net/http"
)

func (h *KafkaHandler) subjects(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.SchemaSubjects(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) subject(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	sv, err := h.mgr.SchemaOf(ctx, cfg, r.URL.Query().Get("subject"), r.URL.Query().Get("version"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, sv)
}

type registerSchemaReq struct {
	Subject    string `json:"subject"`
	SchemaType string `json:"schemaType"`
	Schema     string `json:"schema"`
}

func (h *KafkaHandler) registerSchema(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req registerSchemaReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	id, err := h.mgr.RegisterSchema(ctx, cfg, req.Subject, req.SchemaType, req.Schema)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"id": id})
}

func (h *KafkaHandler) deleteSubject(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true"
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteSubject(ctx, cfg, r.URL.Query().Get("subject"), permanent); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
