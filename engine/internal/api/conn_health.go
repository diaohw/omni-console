package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// 首页「连接总览」用的在线探测。
//
// 只负责给每张卡片点一盏状态灯，不承担故障诊断：失败的连接不返回原因，
// 用户点进工作台后由各页自己的离线空态处理。探测结果按连接 ID 缓存一小段时间，
// 避免每次切回首页都把 15 条目标全部重连一遍。
const (
	connHealthTTL     = 45 * time.Second
	connHealthConc    = 6
	connHealthTimeout = 4 * time.Second
)

type connHealthEntry struct {
	online bool
	at     time.Time
}

// connHealthItem 单条连接的健康结果。known=false 表示本次探测被取消或超时，
// 状态未知（前端据此不渲染状态灯，而不是误报离线）。
type connHealthItem struct {
	ID     string `json:"id"`
	Online bool   `json:"online"`
	Known  bool   `json:"known"`
}

// connectionsHealth 返回全部连接的在线状态。?force=1 跳过缓存重新探测。
func (h *Handler) connectionsHealth(w http.ResponseWriter, r *http.Request) {
	list, err := h.conns.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	force := r.URL.Query().Get("force") == "1"

	results := make([]connHealthItem, len(list))
	pending := make([]int, 0, len(list))
	now := time.Now()

	h.healthMu.Lock()
	if h.health == nil {
		h.health = make(map[string]connHealthEntry, len(list))
	}
	for i, cfg := range list {
		results[i] = connHealthItem{ID: cfg.ID}
		if e, ok := h.health[cfg.ID]; ok && !force && now.Sub(e.at) < connHealthTTL {
			results[i].Online = e.online
			results[i].Known = true
			continue
		}
		pending = append(pending, i)
	}
	h.healthMu.Unlock()

	if len(pending) > 0 {
		var wg sync.WaitGroup
		sem := make(chan struct{}, connHealthConc)
		for _, idx := range pending {
			cfg := list[idx]
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				ctx, cancel := context.WithTimeout(r.Context(), connHealthTimeout)
				defer cancel()
				probe := *cfg
				err := h.conns.Test(ctx, &probe)
				known := ctx.Err() == nil
				results[idx].Online = err == nil
				results[idx].Known = known
				if known {
					h.healthMu.Lock()
					h.health[cfg.ID] = connHealthEntry{online: err == nil, at: time.Now()}
					h.healthMu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	writeJSON(w, http.StatusOK, results)
}

// forgetHealth 丢弃某条连接的缓存状态（保存或删除后调用）。
func (h *Handler) forgetHealth(id string) {
	h.healthMu.Lock()
	delete(h.health, id)
	h.healthMu.Unlock()
}
