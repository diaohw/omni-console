package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"omni-console/engine/internal/batchjob"
	"omni-console/engine/internal/conn"
	kafkax "omni-console/engine/internal/kafka"
	mqttx "omni-console/engine/internal/mqtt"
	mqx "omni-console/engine/internal/rabbitmq"
	rmqx "omni-console/engine/internal/rocketmq"
	"omni-console/engine/internal/store"
)

const batchOwnerJobID = "batch-1"

func lookupBatch(job *batchjob.Job, err error) batchLookup {
	return func(string) (*batchjob.Job, error) { return job, err }
}

func lookupSim(job *kafkax.SimJob, err error) simLookup {
	return func(string) (*kafkax.SimJob, error) { return job, err }
}

// errorBody 解析 writeErr 输出的 JSON 错误体，并要求它只有一个 error 字段。
func errorBody(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应不是 JSON 错误体: %v, body=%q", err, rec.Body.String())
	}
	if len(out) != 1 {
		t.Fatalf("错误响应应只有一个 error 字段，实际 %v", out)
	}
	return out["error"]
}

func assertJSONError(t *testing.T, rec *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("状态码 = %d，期望 %d，body=%q", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q，期望 JSON 错误", ct)
	}
	if got := errorBody(t, rec); got != want {
		t.Fatalf("错误文案 = %q，期望 %q", got, want)
	}
}

func TestOwnedBatchJob(t *testing.T) {
	wantErr := "找不到批量投递任务 " + batchOwnerJobID
	owned := &batchjob.Job{ID: batchOwnerJobID, ConnID: "conn-a", Status: "running", Targets: []string{"secret-topic"}}
	cases := []struct {
		name   string
		connID string
		lookup batchLookup
		wantOK bool
	}{
		{name: "owner can read", connID: "conn-a", lookup: lookupBatch(owned, nil), wantOK: true},
		{name: "foreign connection", connID: "conn-b", lookup: lookupBatch(owned, nil)},
		{name: "empty conn id", connID: "", lookup: lookupBatch(owned, nil)},
		{name: "missing job", connID: "conn-a", lookup: lookupBatch(nil, fmt.Errorf("backend detail: index corrupted"))},
		{name: "nil snapshot without error", connID: "conn-a", lookup: lookupBatch(nil, nil)},
		{name: "nil lookup", connID: "conn-a", lookup: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job, err := ownedBatchJob(batchOwnerJobID, tc.connID, tc.lookup)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("owner 读取失败: %v", err)
				}
				if job != owned {
					t.Fatalf("owner 应拿到原任务快照")
				}
				return
			}
			if job != nil {
				t.Fatalf("不应返回任务快照，实际 %+v", job)
			}
			if err == nil {
				t.Fatalf("应返回 404 错误")
			}
			if err.Error() != wantErr {
				t.Fatalf("错误文案 = %q，期望 %q（不得暴露内部错误或其他连接信息）", err.Error(), wantErr)
			}
			if strings.Contains(err.Error(), "backend detail") || strings.Contains(err.Error(), "conn-b") {
				t.Fatalf("错误泄露了内部细节: %q", err.Error())
			}
		})
	}
}

func TestBatchStatusOwnershipHTTP(t *testing.T) {
	wantErr := "找不到批量投递任务 " + batchOwnerJobID
	foreign := &batchjob.Job{
		ID: batchOwnerJobID, ConnID: "conn-b", Kind: "mqtt", Status: "running",
		Targets:  []string{"secret-topic"},
		ByTarget: []batchjob.TargetResult{{Target: "secret-topic", Sent: 7}},
	}
	for _, tc := range []struct {
		name   string
		lookup batchLookup
	}{
		{name: "foreign job", lookup: lookupBatch(foreign, nil)},
		{name: "missing job", lookup: lookupBatch(nil, fmt.Errorf("找不到批量投递任务 %s", batchOwnerJobID))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeBatchStatus(rec, batchOwnerJobID, "conn-a", tc.lookup)
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			if body := rec.Body.String(); strings.Contains(body, "secret-topic") || strings.Contains(body, "conn-b") {
				t.Fatalf("404 响应泄露了其他连接的任务内容: %q", body)
			}
		})
	}

	t.Run("owner gets snapshot", func(t *testing.T) {
		owned := &batchjob.Job{ID: batchOwnerJobID, ConnID: "conn-a", Kind: "mqtt", Status: "done", Targets: []string{"ok-topic"}}
		var gotID string
		rec := httptest.NewRecorder()
		writeBatchStatus(rec, batchOwnerJobID, "conn-a", func(id string) (*batchjob.Job, error) {
			gotID = id
			return owned, nil
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
		}
		if gotID != batchOwnerJobID {
			t.Fatalf("查询 jobID = %q，期望 %q", gotID, batchOwnerJobID)
		}
		var job batchjob.Job
		if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
			t.Fatalf("解析响应失败: %v", err)
		}
		if job.ID != batchOwnerJobID || job.ConnID != "conn-a" || job.Status != "done" {
			t.Fatalf("返回的任务不符合预期: id=%q connId=%q status=%q", job.ID, job.ConnID, job.Status)
		}
	})
}

func TestCancelBatchOwnershipHTTP(t *testing.T) {
	wantErr := "找不到批量投递任务 " + batchOwnerJobID
	foreign := &batchjob.Job{ID: batchOwnerJobID, ConnID: "conn-b", Status: "running"}
	for _, tc := range []struct {
		name   string
		lookup batchLookup
	}{
		{name: "foreign job", lookup: lookupBatch(foreign, nil)},
		{name: "missing job", lookup: lookupBatch(nil, fmt.Errorf("找不到批量投递任务 %s", batchOwnerJobID))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cancelled := []string{}
			rec := httptest.NewRecorder()
			cancelOwnedBatch(rec, batchOwnerJobID, "conn-a", tc.lookup, func(id string) error {
				cancelled = append(cancelled, id)
				return nil
			})
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			if len(cancelled) != 0 {
				t.Fatalf("不应取消其他连接的任务，CancelBatch 被调用: %v", cancelled)
			}
		})
	}

	t.Run("owner can cancel", func(t *testing.T) {
		owned := &batchjob.Job{ID: batchOwnerJobID, ConnID: "conn-a", Status: "running"}
		cancelled := []string{}
		rec := httptest.NewRecorder()
		cancelOwnedBatch(rec, batchOwnerJobID, "conn-a", lookupBatch(owned, nil), func(id string) error {
			cancelled = append(cancelled, id)
			return nil
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
		}
		var out map[string]bool
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("解析响应失败: %v", err)
		}
		if !out["ok"] {
			t.Fatalf("响应应为 {\"ok\":true}，实际 %v", out)
		}
		if len(cancelled) != 1 || cancelled[0] != batchOwnerJobID {
			t.Fatalf("CancelBatch 调用参数 = %v，期望 [%s]", cancelled, batchOwnerJobID)
		}
	})

	t.Run("owner cancel failure stays 404", func(t *testing.T) {
		owned := &batchjob.Job{ID: batchOwnerJobID, ConnID: "conn-a", Status: "done"}
		rec := httptest.NewRecorder()
		cancelOwnedBatch(rec, batchOwnerJobID, "conn-a", lookupBatch(owned, nil), func(id string) error {
			return fmt.Errorf("找不到批量投递任务 %s", id)
		})
		assertJSONError(t, rec, http.StatusNotFound, wantErr)
	})
}

func TestBatchStreamOwnershipHTTP(t *testing.T) {
	wantErr := "找不到批量投递任务 " + batchOwnerJobID
	foreign := &batchjob.Job{
		ID: batchOwnerJobID, ConnID: "conn-b", Kind: "mqtt", Status: "done",
		Targets: []string{"secret-topic"},
	}
	for _, tc := range []struct {
		name   string
		lookup batchLookup
	}{
		{name: "foreign job", lookup: lookupBatch(foreign, nil)},
		{name: "missing job", lookup: lookupBatch(nil, fmt.Errorf("找不到批量投递任务 %s", batchOwnerJobID))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			watchCalls := 0
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/mqtt/conn-a/publish/batch/"+batchOwnerJobID+"/stream", nil)
			streamOwnedBatch(rec, req, batchOwnerJobID, "conn-a", tc.lookup, func(string) (*batchjob.Job, <-chan *batchjob.Job, func()) {
				watchCalls++
				ch := make(chan *batchjob.Job)
				close(ch)
				// 故意返回其他连接的任务：若校验失效，这里会以 200 + SSE 暴露出去。
				return foreign, ch, func() {}
			})
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			if watchCalls != 0 {
				t.Fatalf("归属校验通过前不应订阅任务，WatchBatch 被调用 %d 次", watchCalls)
			}
			if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "text/event-stream") {
				t.Fatalf("404 响应不应带 SSE Content-Type: %q", ct)
			}
			if rec.Flushed {
				t.Fatalf("404 响应不应写入/刷新 SSE 流")
			}
			if body := rec.Body.String(); strings.Contains(body, "event: snapshot") || strings.Contains(body, "secret-topic") {
				t.Fatalf("404 响应泄露了流数据: %q", body)
			}
		})
	}

	t.Run("owner receives terminal snapshot", func(t *testing.T) {
		owned := &batchjob.Job{
			ID: batchOwnerJobID, ConnID: "conn-a", Kind: "mqtt", Status: "done",
			Targets: []string{"ok-topic"},
		}
		watchCalls := 0
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/mqtt/conn-a/publish/batch/"+batchOwnerJobID+"/stream", nil)
		streamOwnedBatch(rec, req, batchOwnerJobID, "conn-a", lookupBatch(owned, nil), func(id string) (*batchjob.Job, <-chan *batchjob.Job, func()) {
			watchCalls++
			if id != batchOwnerJobID {
				t.Errorf("订阅 jobID = %q，期望 %q", id, batchOwnerJobID)
			}
			ch := make(chan *batchjob.Job)
			close(ch)
			return owned, ch, func() {}
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
			t.Fatalf("Content-Type = %q，期望 SSE", ct)
		}
		if watchCalls != 1 {
			t.Fatalf("WatchBatch 调用次数 = %d，期望 1", watchCalls)
		}
		if !rec.Flushed {
			t.Fatalf("SSE 快照应被 Flush")
		}
		body := rec.Body.String()
		if !strings.Contains(body, "event: snapshot\ndata: ") || !strings.Contains(body, `"id":"batch-1"`) || !strings.Contains(body, `"connId":"conn-a"`) {
			t.Fatalf("SSE 响应缺少任务快照: %q", body)
		}
	})

	t.Run("owner receives progress then terminal snapshot", func(t *testing.T) {
		running := &batchjob.Job{
			ID: batchOwnerJobID, ConnID: "conn-a", Kind: "mqtt", Status: "running",
			Targets: []string{"ok-topic"}, Sent: 1, Total: 2,
		}
		done := &batchjob.Job{
			ID: batchOwnerJobID, ConnID: "conn-a", Kind: "mqtt", Status: "done",
			Targets: []string{"ok-topic"}, Sent: 2, Total: 2,
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/mqtt/conn-a/publish/batch/"+batchOwnerJobID+"/stream", nil)
		streamOwnedBatch(rec, req, batchOwnerJobID, "conn-a", lookupBatch(running, nil), func(string) (*batchjob.Job, <-chan *batchjob.Job, func()) {
			ch := make(chan *batchjob.Job, 1)
			ch <- done
			close(ch)
			return running, ch, func() {}
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
		}
		if n := strings.Count(rec.Body.String(), "event: snapshot"); n != 2 {
			t.Fatalf("快照事件数 = %d，期望 2，body=%q", n, rec.Body.String())
		}
	})
}

func TestSimJobOwnershipHTTP(t *testing.T) {
	wantErr := "kafka: 找不到模拟发送任务 " + batchOwnerJobID
	foreign := &kafkax.SimJob{
		ID: batchOwnerJobID, ConnID: "conn-b", Status: "running", Topics: []string{"secret-topic"},
	}
	for _, tc := range []struct {
		name   string
		lookup simLookup
	}{
		{name: "foreign job", lookup: lookupSim(foreign, nil)},
		{name: "missing job", lookup: lookupSim(nil, fmt.Errorf("kafka: 找不到模拟发送任务 %s", batchOwnerJobID))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// simStatus
			rec := httptest.NewRecorder()
			writeSimStatus(rec, batchOwnerJobID, "conn-a", tc.lookup)
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			if body := rec.Body.String(); strings.Contains(body, "secret-topic") || strings.Contains(body, "conn-b") {
				t.Fatalf("404 响应泄露了其他连接的模拟任务内容: %q", body)
			}

			// cancelSim：归属校验不通过时绝不能调用 CancelSim
			cancelCalls := 0
			rec = httptest.NewRecorder()
			cancelOwnedSim(rec, batchOwnerJobID, "conn-a", tc.lookup, func(string) error {
				cancelCalls++
				return nil
			})
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			if cancelCalls != 0 {
				t.Fatalf("不应取消其他连接的模拟任务，CancelSim 被调用 %d 次", cancelCalls)
			}

			// simStream 在 WatchSim / 写 SSE 头之前调用的归属校验
			if job, err := ownedSimJob(batchOwnerJobID, "conn-a", tc.lookup); err == nil || job != nil {
				t.Fatalf("跨连接/缺失的模拟任务不应通过归属校验: job=%+v err=%v", job, err)
			} else if err.Error() != wantErr {
				t.Fatalf("错误文案 = %q，期望 %q", err.Error(), wantErr)
			}
		})
	}

	t.Run("owner gets status and can cancel", func(t *testing.T) {
		owned := &kafkax.SimJob{
			ID: batchOwnerJobID, ConnID: "conn-a", Status: "done", Topics: []string{"ok-topic"},
		}
		rec := httptest.NewRecorder()
		writeSimStatus(rec, batchOwnerJobID, "conn-a", lookupSim(owned, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
		}
		var snap kafkax.SimJob
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
			t.Fatalf("解析响应失败: %v", err)
		}
		if snap.ID != batchOwnerJobID || snap.ConnID != "conn-a" || snap.Status != "done" {
			t.Fatalf("返回的模拟任务不符合预期: id=%q connId=%q status=%q", snap.ID, snap.ConnID, snap.Status)
		}

		cancelled := []string{}
		rec = httptest.NewRecorder()
		cancelOwnedSim(rec, batchOwnerJobID, "conn-a", lookupSim(owned, nil), func(id string) error {
			cancelled = append(cancelled, id)
			return nil
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
		}
		var out map[string]bool
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("解析响应失败: %v", err)
		}
		if !out["ok"] {
			t.Fatalf("响应应为 {\"ok\":true}，实际 %v", out)
		}
		if len(cancelled) != 1 || cancelled[0] != batchOwnerJobID {
			t.Fatalf("CancelSim 调用参数 = %v，期望 [%s]", cancelled, batchOwnerJobID)
		}
	})
}

// ownershipTestEnv 用真实 conn.Service + 各 MQ Manager 组装一个只注册路由的 mux，
// 用于验证实际端点的归属接线，而不是只测 helper。
type ownershipTestEnv struct {
	mux       *http.ServeMux
	conns     *conn.Service
	mqttMgr   *mqttx.Manager
	rabbitMgr *mqx.Manager
	rocketMgr *rmqx.Manager
	kafkaMgr  *kafkax.Manager
}

func newOwnershipTestEnv(t *testing.T) *ownershipTestEnv {
	t.Helper()
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "batch_owner_test.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	conns := conn.NewService(st, func(context.Context, *conn.ConnConfig) error { return nil }, conn.DeriveMasterKey("batch-owner-test"))
	testConns := []struct {
		id  string
		typ conn.ConnType
	}{
		{"batch-mqtt-a", conn.TypeMQTT}, {"batch-mqtt-b", conn.TypeMQTT},
		{"batch-rabbit-a", conn.TypeRabbitMQ}, {"batch-rabbit-b", conn.TypeRabbitMQ},
		{"batch-rocket-a", conn.TypeRocketMQ}, {"batch-rocket-b", conn.TypeRocketMQ},
		{"batch-kafka-a", conn.TypeKafka}, {"batch-kafka-b", conn.TypeKafka},
	}
	for _, c := range testConns {
		if err := conns.Save(&conn.ConnConfig{ID: c.id, Name: c.id, Type: c.typ, Host: "127.0.0.1", Port: 1}); err != nil {
			t.Fatalf("保存测试连接 %s 失败: %v", c.id, err)
		}
	}
	env := &ownershipTestEnv{
		mux:       http.NewServeMux(),
		conns:     conns,
		mqttMgr:   mqttx.NewManager(nil),
		rabbitMgr: mqx.NewManager(nil),
		rocketMgr: rmqx.NewManager(nil),
		kafkaMgr:  kafkax.NewManager(nil),
	}
	NewMQTTHandler(env.mqttMgr, conns).Register(env.mux)
	NewRabbitMQHandler(env.rabbitMgr, conns).Register(env.mux)
	NewRocketMQHandler(env.rocketMgr, conns).Register(env.mux)
	NewKafkaHandler(env.kafkaMgr, conns).Register(env.mux)
	return env
}

func (e *ownershipTestEnv) serve(method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// TestBatchEndpointsRejectForeignConnection 走真实路由，验证三组 MQ 的
// status / stream / cancel 都不会把别人的批量任务暴露或取消。
// 任务用 127.0.0.1:1 上的不可达连接启动，投递在后台失败，不影响归属断言。
func TestBatchEndpointsRejectForeignConnection(t *testing.T) {
	env := newOwnershipTestEnv(t)

	mqttCfg, err := env.conns.Get("batch-mqtt-b")
	if err != nil {
		t.Fatalf("读取 mqtt 连接失败: %v", err)
	}
	mqttJob, err := env.mqttMgr.StartBatch(mqttCfg, mqttx.BatchRequest{Topic: "secret-topic", Payload: "p", Count: 1000, Rate: 100})
	if err != nil {
		t.Fatalf("启动 mqtt 任务失败: %v", err)
	}
	rabbitCfg, err := env.conns.Get("batch-rabbit-b")
	if err != nil {
		t.Fatalf("读取 rabbitmq 连接失败: %v", err)
	}
	rabbitJob, err := env.rabbitMgr.StartBatch(rabbitCfg, mqx.BatchRequest{Vhost: "/", RoutingKey: "secret-topic", Payload: "p", Count: 1000, Rate: 100})
	if err != nil {
		t.Fatalf("启动 rabbitmq 任务失败: %v", err)
	}
	rocketCfg, err := env.conns.Get("batch-rocket-b")
	if err != nil {
		t.Fatalf("读取 rocketmq 连接失败: %v", err)
	}
	rocketJob, err := env.rocketMgr.StartBatch(rocketCfg, rmqx.BatchRequest{Topic: "secret-topic", Payload: "p", Count: 1000, Rate: 100})
	if err != nil {
		t.Fatalf("启动 rocketmq 任务失败: %v", err)
	}

	for _, tc := range []struct {
		name     string
		prefix   string
		ownerID  string
		jobID    string
		statusOf func(string) (*batchjob.Job, error)
	}{
		{
			name: "mqtt", prefix: "/api/mqtt/batch-mqtt-a/publish/batch/", ownerID: "batch-mqtt-b",
			jobID: mqttJob.ID, statusOf: env.mqttMgr.BatchOf,
		},
		{
			name: "rabbitmq", prefix: "/api/rabbitmq/batch-rabbit-a/publish/batch/", ownerID: "batch-rabbit-b",
			jobID: rabbitJob.ID, statusOf: env.rabbitMgr.BatchOf,
		},
		{
			name: "rocketmq", prefix: "/api/rocketmq/batch-rocket-a/publish/batch/", ownerID: "batch-rocket-b",
			jobID: rocketJob.ID, statusOf: env.rocketMgr.BatchOf,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantErr := "找不到批量投递任务 " + tc.jobID

			// 1) 查询：跨连接 404，响应里不能带任务内容
			rec := env.serve(http.MethodGet, tc.prefix+tc.jobID)
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			if body := rec.Body.String(); strings.Contains(body, "secret-topic") || strings.Contains(body, tc.ownerID) {
				t.Fatalf("跨连接查询泄露了任务内容: %q", body)
			}

			// 2) 取消：跨连接 404，且任务没有被取消
			rec = env.serve(http.MethodPost, tc.prefix+tc.jobID+"/cancel")
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			cur, err := tc.statusOf(tc.jobID)
			if err != nil {
				t.Fatalf("读取任务状态失败: %v", err)
			}
			if cur.Status == "cancelled" {
				t.Fatalf("跨连接 cancel 不应取消任务，当前状态 %q", cur.Status)
			}

			// 3) SSE：跨连接 404，不能进入事件流
			rec = env.serve(http.MethodGet, tc.prefix+tc.jobID+"/stream")
			assertJSONError(t, rec, http.StatusNotFound, wantErr)
			if rec.Flushed {
				t.Fatalf("跨连接 stream 不应开始写 SSE")
			}
			if body := rec.Body.String(); strings.Contains(body, "event: snapshot") || strings.Contains(body, "secret-topic") {
				t.Fatalf("跨连接 stream 泄露了流数据: %q", body)
			}

			// 4) 归属连接仍可正常查询
			ownerPrefix := strings.Replace(tc.prefix, "-a/", "-b/", 1)
			rec = env.serve(http.MethodGet, ownerPrefix+tc.jobID)
			if rec.Code != http.StatusOK {
				t.Fatalf("归属连接查询状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
			}
			var job batchjob.Job
			if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
				t.Fatalf("解析 owner 响应失败: %v", err)
			}
			if job.ID != tc.jobID || job.ConnID != tc.ownerID {
				t.Fatalf("owner 查询返回了错误任务: id=%q connId=%q", job.ID, job.ConnID)
			}

			// 5) 归属连接仍可正常取消
			rec = env.serve(http.MethodPost, ownerPrefix+tc.jobID+"/cancel")
			if rec.Code != http.StatusOK {
				t.Fatalf("归属连接取消状态码 = %d，期望 200，body=%q", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestKafkaSimHandlersRejectMissingJob 走真实路由验证 sim 三个端点在任务不存在时
// 都是 JSON 404，特别是 stream 不会提前写 SSE 头。跨连接语义由 TestSimJobOwnershipHTTP
// 通过同一 helper 覆盖（StartSim 需要真实 Kafka broker，无法在单测里造出 SimJob）。
func TestKafkaSimHandlersRejectMissingJob(t *testing.T) {
	env := newOwnershipTestEnv(t)
	const simID = "sim-missing"
	wantErr := "kafka: 找不到模拟发送任务 " + simID
	prefix := "/api/kafka/batch-kafka-a/produce/sim/" + simID

	rec := env.serve(http.MethodGet, prefix)
	assertJSONError(t, rec, http.StatusNotFound, wantErr)

	rec = env.serve(http.MethodPost, prefix+"/cancel")
	assertJSONError(t, rec, http.StatusNotFound, wantErr)

	rec = env.serve(http.MethodGet, prefix+"/stream")
	assertJSONError(t, rec, http.StatusNotFound, wantErr)
	if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "text/event-stream") {
		t.Fatalf("不存在的模拟任务不应返回 SSE Content-Type: %q", ct)
	}
	if rec.Flushed {
		t.Fatalf("不存在的模拟任务不应开始写 SSE")
	}
}
