package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"omni-console/engine/internal/conn"
	kafkax "omni-console/engine/internal/kafka"
)

// kafkaRequestTimeout 单次 Kafka 请求（取元数据、列 topic/group 等）的上限。
// 前端的 axios 超时是 30s，这里必须更早收口，才能返回「为什么超时」而不是一句干巴巴的 timeout。
const kafkaRequestTimeout = 20 * time.Second

// KafkaHandler Kafka 操作 HTTP API。
type KafkaHandler struct {
	mgr   *kafkax.Manager
	conns *conn.Service
}

// NewKafkaHandler 构造 Kafka Handler。
func NewKafkaHandler(mgr *kafkax.Manager, conns *conn.Service) *KafkaHandler {
	return &KafkaHandler{mgr: mgr, conns: conns}
}

// Register 注册 Kafka 路由。
func (h *KafkaHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/kafka/{id}/cluster", h.cluster)
	mux.HandleFunc("GET /api/kafka/{id}/topics", h.topics)
	mux.HandleFunc("POST /api/kafka/{id}/topics", h.createTopic)
	mux.HandleFunc("DELETE /api/kafka/{id}/topics", h.deleteTopic)
	mux.HandleFunc("GET /api/kafka/{id}/groups", h.groups)
	mux.HandleFunc("DELETE /api/kafka/{id}/groups", h.deleteGroup)
	mux.HandleFunc("GET /api/kafka/{id}/groupmembers", h.groupMembers)
	mux.HandleFunc("GET /api/kafka/{id}/messages", h.messages)
	mux.HandleFunc("GET /api/kafka/{id}/messages/stream", h.messagesStream)
	mux.HandleFunc("GET /api/kafka/{id}/messages/search", h.searchMessages)
	mux.HandleFunc("GET /api/kafka/{id}/partitions", h.partitions)
	mux.HandleFunc("POST /api/kafka/{id}/produce", h.produce)
	mux.HandleFunc("GET /api/kafka/{id}/grouplags", h.grouplags)
	mux.HandleFunc("POST /api/kafka/{id}/groups/offsets", h.resetOffsets)
	mux.HandleFunc("POST /api/kafka/{id}/groups/offsets/import", h.importOffsets)
	mux.HandleFunc("POST /api/kafka/{id}/groups/clean", h.cleanGroups)
	mux.HandleFunc("POST /api/kafka/{id}/deleterecords", h.deleteRecords)
	mux.HandleFunc("GET /api/kafka/{id}/topicconfigs", h.topicConfigs)
	mux.HandleFunc("PUT /api/kafka/{id}/topicconfigs", h.alterTopicConfigs)
	mux.HandleFunc("POST /api/kafka/{id}/partitions", h.createPartitions)
	mux.HandleFunc("GET /api/kafka/{id}/topicstats", h.topicStats)
	mux.HandleFunc("POST /api/kafka/{id}/topics/reassign", h.reassign)
	mux.HandleFunc("POST /api/kafka/{id}/topics/elect", h.electLeaders)
	mux.HandleFunc("POST /api/kafka/{id}/topics/batchdelete", h.batchDeleteTopics)
	mux.HandleFunc("GET /api/kafka/{id}/health", h.clusterHealth)
	mux.HandleFunc("GET /api/kafka/{id}/brokerconfigs", h.brokerConfigs)
	mux.HandleFunc("POST /api/kafka/{id}/brokerconfigs", h.alterBrokerConfigs)
	mux.HandleFunc("GET /api/kafka/{id}/logdirs", h.logDirs)
	mux.HandleFunc("GET /api/kafka/{id}/acls", h.acls)
	mux.HandleFunc("POST /api/kafka/{id}/acls", h.createACL)
	mux.HandleFunc("DELETE /api/kafka/{id}/acls", h.deleteACL)
	mux.HandleFunc("POST /api/kafka/{id}/produce/sim", h.startSim)
	mux.HandleFunc("GET /api/kafka/{id}/produce/sim/{job}", h.simStatus)
	mux.HandleFunc("GET /api/kafka/{id}/produce/sim/{job}/stream", h.simStream)
	mux.HandleFunc("POST /api/kafka/{id}/produce/sim/{job}/cancel", h.cancelSim)
	mux.HandleFunc("GET /api/kafka/{id}/subjects", h.subjects)
	mux.HandleFunc("GET /api/kafka/{id}/subject", h.subject)
	mux.HandleFunc("POST /api/kafka/{id}/subjects", h.registerSchema)
	mux.HandleFunc("DELETE /api/kafka/{id}/subjects", h.deleteSubject)
}

// timedCtx 给单次请求套上统一上限，避免监听器不可达时代理层一直挂着。
func timedCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), kafkaRequestTimeout)
}

func (h *KafkaHandler) topics(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.Topics(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// cluster 返回集群概览（cluster id / controller / broker 列表），
// 用于在界面上核对「我填的地址」和「broker 自报的地址」是否一致。
func (h *KafkaHandler) cluster(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	info, err := h.mgr.Cluster(ctx, cfg)
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *KafkaHandler) partitions(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := timedCtx(r)
	defer cancel()
	list, err := h.mgr.TopicPartitions(ctx, cfg, r.URL.Query().Get("topic"))
	if err != nil {
		writeKafkaErr(w, cfg, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// writeKafkaErr 把 Kafka 侧错误映射成合适的 HTTP 状态码：// broker 不可达（超时 / 连接被拒 / DNS 失败 / SASL 被拒）返回 502/504，
// 其余才是本服务的 500。具体原因由 kafka.Explain 负责翻译成可操作提示。
func writeKafkaErr(w http.ResponseWriter, _ *conn.ConnConfig, err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		writeErr(w, http.StatusGatewayTimeout, fmt.Errorf(
			"kafka: 在 %s 内未取到元数据，已中止本次请求；%v", kafkaRequestTimeout, err,
		))
		return
	}
	if timeout, ok := kafkax.IsUnreachable(err); ok {
		status := http.StatusBadGateway
		if timeout {
			status = http.StatusGatewayTimeout
		}
		writeErr(w, status, err)
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}
