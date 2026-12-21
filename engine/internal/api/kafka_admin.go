package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	kafkax "omni-console/engine/internal/kafka"
)

type createTopicReq struct {
	Name              string `json:"name"`
	Partitions        int32  `json:"partitions"`
	ReplicationFactor int16  `json:"replicationFactor"`
}

func (h *KafkaHandler) createTopic(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req createTopicReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.CreateTopic(ctx, cfg, req.Name, req.Partitions, req.ReplicationFactor); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) deleteTopic(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	topic := r.URL.Query().Get("topic")
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteTopic(ctx, cfg, topic); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// topicStats 主题消息量估算（只算条数）。
func (h *KafkaHandler) topicStats(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.TopicStats(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// reassign 副本重分配：dryRun 只返回计划，执行时把用户确认过的计划原样传回来。
func (h *KafkaHandler) reassign(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Topic       string                       `json:"topic"`
		Assignments []kafkax.PartitionAssignment `json:"assignments"`
		DryRun      bool                         `json:"dryRun"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	plan, err := h.mgr.ApplyReassign(ctx, cfg, req.Topic, req.Assignments, req.DryRun)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"assignments": plan, "dryRun": req.DryRun})
}

// electLeaders 触发 leader 选举（首选副本 / 可用副本）。
func (h *KafkaHandler) electLeaders(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Topic      string  `json:"topic"`
		Partitions []int32 `json:"partitions"`
		Preferred  bool    `json:"preferred"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	done, err := h.mgr.ElectLeaders(ctx, cfg, req.Topic, req.Partitions, req.Preferred)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"partitions": done, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"partitions": done})
}

// batchDeleteTopics 批量删除主题，返回成功列表与逐条失败原因。
func (h *KafkaHandler) batchDeleteTopics(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req struct {
		Topics []string `json:"topics"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	ok, failed, err := h.mgr.DeleteTopics(ctx, cfg, req.Topics)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": ok, "failed": failed})
}

type deleteRecordsReq struct {
	Topic  string           `json:"topic"`
	UpTo   map[string]int64 `json:"upTo"` // 分区号(字符串) -> 截断 offset
	ToEnd  bool             `json:"toEnd"`
	DryRun bool             `json:"dryRun"`
}

func (h *KafkaHandler) deleteRecords(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req deleteRecordsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	upTo := map[int32]int64{}
	for k, v := range req.UpTo {
		p, err := strconv.Atoi(k)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("分区号 %q 不合法", k))
			return
		}
		upTo[int32(p)] = v
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.DeleteRecords(ctx, cfg, req.Topic, upTo, req.ToEnd, req.DryRun)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) topicConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.TopicConfigs(ctx, cfg, r.URL.Query().Get("topic"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type alterConfigsReq struct {
	Topic   string               `json:"topic"`
	Configs []kafkax.ConfigEntry `json:"configs"`
}

func (h *KafkaHandler) alterTopicConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req alterConfigsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.AlterTopicConfigs(ctx, cfg, req.Topic, req.Configs); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type partitionsReq struct {
	Topic string `json:"topic"`
	Total int32  `json:"total"`
}

func (h *KafkaHandler) createPartitions(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req partitionsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.IncreasePartitions(ctx, cfg, req.Topic, req.Total); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) clusterHealth(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	info, err := h.mgr.ClusterHealthOf(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *KafkaHandler) brokerConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var brokers []int32
	for _, s := range r.URL.Query()["broker"] {
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("broker 编号 %q 不合法", s))
			return
		}
		brokers = append(brokers, int32(n))
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.BrokerConfigs(ctx, cfg, brokers)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type alterBrokerConfigsReq struct {
	Broker  int32                `json:"broker"`
	Configs []kafkax.ConfigEntry `json:"configs"`
}

func (h *KafkaHandler) alterBrokerConfigs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req alterBrokerConfigsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.AlterBrokerConfigs(ctx, cfg, req.Broker, req.Configs); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) logDirs(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.LogDirs(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) acls(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.ACLs(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *KafkaHandler) createACL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req kafkax.ACLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.CreateACL(ctx, cfg, req); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *KafkaHandler) deleteACL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req kafkax.ACLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	if err := h.mgr.DeleteACL(ctx, cfg, req); err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
