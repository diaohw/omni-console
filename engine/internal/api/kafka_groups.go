package api

import (
	"encoding/json"
	"net/http"

	kafkax "omni-console/engine/internal/kafka"
)

// groupMembers 返回所有消费者组及其在线客户端成员（clientID / clientHost / 订阅主题）。
func (h *KafkaHandler) groupMembers(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.GroupMembers(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) deleteGroup(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	group := r.URL.Query().Get("group")
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteGroup(ctx, cfg, group); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) groups(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.Groups(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) grouplags(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.GroupLags(ctx, cfg, r.URL.Query().Get("group"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// resetOffsets 重置消费者组位点；dryRun=true 时只返回将要改成的值，不落盘。
func (h *KafkaHandler) resetOffsets(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req kafkax.OffsetResetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.ResetGroupOffsets(ctx, cfg, req)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// importOffsets 按清单提交消费者组位点（位点 CSV 导入 / 迁移场景）。
func (h *KafkaHandler) importOffsets(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Group  string             `json:"group"`
		Rows   []kafkax.OffsetRow `json:"rows"`
		DryRun bool               `json:"dryRun"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.ImportGroupOffsets(ctx, cfg, req.Group, req.Rows, req.DryRun)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// cleanGroups 批量清理空消费者组；dryRun 时只返回候选。
func (h *KafkaHandler) cleanGroups(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	dryRun := r.URL.Query().Get("dryRun") == "1" || r.URL.Query().Get("dryRun") == "true"
	ctx, cancel := timedCtx(r)
	defer cancel()
	groups, err := h.mgr.CleanEmptyGroups(ctx, cfg, dryRun)
	if err != nil {
		// 部分失败时也把成功清掉的组带回去，前端能看到实际进度
		writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "dryRun": dryRun})
}
