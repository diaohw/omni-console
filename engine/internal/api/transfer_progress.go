package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"omni-console/engine/internal/conn"
)

/*
导入 / 导出的实时进度。

设计要点：
  - 前端生成 taskId，随「开始导出/导入」的请求带上；同时并行订阅 SSE 读进度。
  - 引擎侧只保存一份最新快照（不是事件流），SSE 端点 200ms 轮询快照、内容变化才下发。
    好处：订阅晚了几秒也能立刻拿到当前状态，不需要回放历史事件。
  - 导出走的是「生成文件」这条长连接，没法在响应里塞进度，所以进度必须走旁路通道。
*/

// TransferProgress 一次导入/导出任务的实时进度快照。
type TransferProgress struct {
	TaskID string `json:"taskId"`
	// Phase export / import
	Phase string `json:"phase"`
	// Stage 当前阶段的人话描述，例如「正在导出数据」
	Stage string `json:"stage"`
	// Table 当前处理的表；TableIndex 从 1 开始
	Table      string `json:"table"`
	TableIndex int    `json:"tableIndex"`
	TableTotal int    `json:"tableTotal"`
	// Rows 已处理数据行数
	Rows int64 `json:"rows"`
	// Statements 已执行语句数（导入）
	Statements int64 `json:"statements"`
	// Batches 已下发到数据库的物理语句数（导入）
	Batches int64 `json:"batches"`
	// BytesRead 已读取的脚本字节数（导入）；TotalBytes 为 0 表示前端没告诉总大小
	BytesRead  int64 `json:"bytesRead"`
	TotalBytes int64 `json:"totalBytes"`
	// BytesOut 已写给客户端的字节数（导出，精确值）
	BytesOut int64 `json:"bytesOut"`
	// TotalRows 预计要导出的总行数（导出，按方言的行数估算，仅用于算百分比）
	TotalRows int64 `json:"totalRows"`
	// Failed 失败条数
	Failed int64 `json:"failed"`
	// Finished 任务是否已结束（成功或失败都会置 true，随后端点关闭连接）
	Finished bool `json:"finished"`
	// Error 结束时的错误信息（为空表示正常完成）
	Error     string `json:"error"`
	ElapsedMs int64  `json:"elapsedMs"`
}

type progressSink struct {
	mu      sync.Mutex
	p       TransferProgress
	start   time.Time
	waiters int
	doneAt  time.Time
}

var progressRegistry = struct {
	mu sync.Mutex
	m  map[string]*progressSink
}{m: map[string]*progressSink{}}

// newProgressSink 注册一个任务；taskID 为空时返回 nil（调用方所有方法需 nil 安全）。
func newProgressSink(taskID, phase string, totalBytes int64) *progressSink {
	if taskID == "" {
		return nil
	}
	s := &progressSink{start: time.Now()}
	s.p = TransferProgress{TaskID: taskID, Phase: phase, TotalBytes: totalBytes}
	progressRegistry.mu.Lock()
	progressRegistry.m[taskID] = s
	progressRegistry.mu.Unlock()
	return s
}

func lookupProgressSink(taskID string) *progressSink {
	progressRegistry.mu.Lock()
	defer progressRegistry.mu.Unlock()
	return progressRegistry.m[taskID]
}

// Update 以闭包方式改快照，锁只覆盖结构体拷贝。
func (s *progressSink) Update(fn func(p *TransferProgress)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	fn(&s.p)
	s.p.ElapsedMs = time.Since(s.start).Milliseconds()
	s.mu.Unlock()
}

// Finish 结束任务：置 Finished 并让注册表在 2 分钟后回收。
func (s *progressSink) Finish(errMsg string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.p.Finished = true
	s.p.Error = errMsg
	s.p.ElapsedMs = time.Since(s.start).Milliseconds()
	s.doneAt = time.Now()
	s.mu.Unlock()
	go func() {
		time.Sleep(2 * time.Minute)
		progressRegistry.mu.Lock()
		if cur := progressRegistry.m[s.p.TaskID]; cur == s {
			delete(progressRegistry.m, s.p.TaskID)
		}
		progressRegistry.mu.Unlock()
	}()
}

func (s *progressSink) snapshot() TransferProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.p
}

// transferProgressStream 把任务进度以 SSE 推给前端。
// 订阅可以先于任务启动：最多等 10s 让对应任务注册进来。
func (h *DatabaseHandler) transferProgressStream(w http.ResponseWriter, r *http.Request) {
	taskID := r.URL.Query().Get("taskId")
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("缺少 taskId 参数"))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("当前服务不支持流式响应"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	// 反向代理（nginx）不要缓冲，否则进度会攒着一起吐
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "event: open\ndata: {\"taskId\":\""+taskID+"\"}\n\n")
	flusher.Flush()

	// 等任务注册（前端先订阅再发请求时，这里会有几百毫秒的空窗）
	var sink *progressSink
	deadline := time.Now().Add(10 * time.Second)
	for {
		if sink = lookupProgressSink(taskID); sink != nil {
			break
		}
		if time.Now().After(deadline) {
			fmt.Fprint(w, "event: missing\ndata: {\"error\":\"任务未启动或已结束\"}\n\n")
			flusher.Flush()
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}

	last := ""
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		p := sink.snapshot()
		if b, err := json.Marshal(p); err == nil {
			if cur := string(b); cur != last {
				last = cur
				fmt.Fprintf(w, "data: %s\n\n", cur)
				flusher.Flush()
			}
		}
		if p.Finished {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

/* ------------------------------------------------------------------ */
/* 统计用的读写包装                                                     */
/* ------------------------------------------------------------------ */
// countingWriter 统计已写出的字节数（导出进度用）。
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// countingReader 统计已读取的字节数（导入进度用）。
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

/* ------------------------------------------------------------------ */
/* 行数估算（导出进度百分比用）                                          */
/* ------------------------------------------------------------------ */

// quoteSQLString 把标识符/字符串转成 SQL 单引号字面量（仅用于系统表查询）。
func quoteSQLString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// toInt64 把驱动返回的行数类字段转成 int64，转不了按 0 处理。
func toInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case []byte:
		n, err := strconv.ParseInt(string(x), 10, 64)
		if err != nil {
			return 0
		}
		return n
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	return 0
}

// estimateTableRows 用方言自带的统计信息快速估算表行数，只服务于进度条。
// InnoDB 的 TABLE_ROWS、PG 的 reltuples 本身就是采样估算值，允许不准；
// 前端按百分比封顶处理，宁可早到 100% 也不要卡在 99%。
func estimateTableRows(ctx context.Context, h *DatabaseHandler, cfg *conn.ConnConfig, schema, table string) int64 {
	var q string
	switch cfg.Type {
	case conn.TypeMySQL:
		q = "SELECT TABLE_ROWS FROM information_schema.TABLES WHERE TABLE_SCHEMA = " +
			quoteSQLString(schema) + " AND TABLE_NAME = " + quoteSQLString(table)
	case conn.TypePostgres:
		q = "SELECT reltuples::bigint FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace" +
			" WHERE n.nspname = " + quoteSQLString(schema) + " AND c.relname = " + quoteSQLString(table)
	case conn.TypeClickHouse:
		q = "SELECT total_rows FROM system.tables WHERE database = " +
			quoteSQLString(schema) + " AND name = " + quoteSQLString(table)
	default:
		return 0
	}
	res, err := h.exec.Query(ctx, cfg, q, 1)
	if err != nil || res == nil || res.RowCount == 0 || len(res.Rows[0]) == 0 {
		return 0
	}
	if n := toInt64(res.Rows[0][0]); n > 0 {
		return n
	}
	return 0
}
