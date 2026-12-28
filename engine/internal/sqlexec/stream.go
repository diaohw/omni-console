package sqlexec

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"omni-console/engine/internal/conn"
)

// 流式查询：把一次 SELECT 拆成「开局 → 多次取块 → 关闭」三段。
// 引擎在服务端持有 *sql.Rows 游标，前端按需增量拉取，
// 避免一个大结果集一次性读进内存再序列化成几十 MB 的 JSON。

var (
	// ErrStreamNotFound 会话不存在：已关闭、已超时回收，或不属于当前连接。
	ErrStreamNotFound = errors.New("查询会话不存在或已结束")
	// ErrTooManyStreams 同一连接同时打开的游标会话超过上限。
	ErrTooManyStreams = errors.New("该连接同时进行的分页查询过多，请先关闭其它结果集")
)

const (
	// StreamDefaultChunk 默认分块行数。
	StreamDefaultChunk = 500
	// StreamMaxChunk 单次取块的行数上限，防止客户端一次要回全量。
	StreamMaxChunk = 5000
	// streamIdleTTL 会话空闲超过该时长自动释放连接与游标。
	// 取 90s：前端翻页/滚动会立刻刷新计时，只有真正没人用的会话才会被回收；
	// 太长会让关掉页面后遗留的游标长期占着数据库连接（QA 实测 3min 阈值下要 195s 才释放）。
	streamIdleTTL = 90 * time.Second
	// streamSweepEvery 回收扫描间隔。
	streamSweepEvery = 15 * time.Second
	// streamMaxRows 单会话累计返回行数兜底上限。
	streamMaxRows = 500_000
	// streamMaxPerConn 单连接同时存活的游标会话上限：
	// 每条会话独占一条数据库连接，不设上限时反复开局就能把连接池吃满。
	streamMaxPerConn = 8
)

// StreamChunk 流式查询的数据块。
type StreamChunk struct {
	QueryID   string   `json:"queryId"`
	Columns   []Column `json:"columns,omitempty"`
	Rows      [][]any  `json:"rows"`
	RowCount  int      `json:"rowCount"`  // 本块行数
	Fetched   int      `json:"fetched"`   // 累计已返回行数
	Done      bool     `json:"done"`      // true 表示结果集已到末尾
	ElapsedMs int64    `json:"elapsedMs"` // 累计耗时（毫秒）
}

// streamSession 一个存活的查询游标。
type streamSession struct {
	id      string
	owner   string // 归属连接 ID（原始路径参数），防止跨连接误用 queryId
	columns []Column
	rows    *sql.Rows
	release func()
	cancel  context.CancelFunc // 会话 ctx 的取消函数：到硬上限或关闭时释放服务端语句
	limit   int                // 累计行数上限，0 表示不限（仍受 streamMaxRows 保护）

	mu      sync.Mutex
	fetched int
	done    bool
	err     error
	elapsed time.Duration
	last    time.Time
	closed  bool
}

// read 从游标读取至多 max 行。返回的 chunk 不含 QueryID / Columns。
func (s *streamSession) read(max int) (*StreamChunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, ErrStreamNotFound
	}
	out := &StreamChunk{Rows: make([][]any, 0, min(max, 64))}
	if s.done {
		out.Fetched = s.fetched
		out.Done = true
		out.ElapsedMs = s.elapsed.Milliseconds()
		return out, nil
	}

	for len(out.Rows) < max {
		if s.limit > 0 && s.fetched >= s.limit {
			s.done = true
			break
		}
		if s.fetched >= streamMaxRows {
			s.done = true
			break
		}
		if !s.rows.Next() {
			s.done = true
			break
		}
		row, err := scanRow(s.rows, len(s.columns))
		if err != nil {
			s.done = true
			s.err = err
			s.closeLocked()
			return nil, err
		}
		out.Rows = append(out.Rows, row)
		s.fetched++
	}
	if s.done {
		if err := endOfRows(s.rows.Err()); err != nil && s.err == nil {
			s.err = err
		}
		s.closeLocked()
	}
	s.last = time.Now()
	out.RowCount = len(out.Rows)
	out.Fetched = s.fetched
	out.Done = s.done
	out.ElapsedMs = s.elapsed.Milliseconds()
	return out, nil
}

// closeLocked 释放游标与独占连接（调用方需持有 s.mu）。
func (s *streamSession) closeLocked() {
	if s.closed {
		return
	}
	s.closed = true
	if s.rows != nil {
		_ = s.rows.Close()
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.release != nil {
		s.release()
		s.release = nil
	}
}

func (s *streamSession) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}

// streamRegistry 会话注册表 + 空闲回收。
type streamRegistry struct {
	mu       sync.Mutex
	sessions map[string]*streamSession
	seq      atomic.Uint64
	stopOnce sync.Once
	stop     chan struct{}
}

func newStreamRegistry() *streamRegistry {
	return &streamRegistry{
		sessions: map[string]*streamSession{},
		stop:     make(chan struct{}),
	}
}

// nextID 生成会话 ID：前缀 s 便于日志区分。
func (r *streamRegistry) nextID() string {
	return fmt.Sprintf("s%d-%d", time.Now().UnixNano(), r.seq.Add(1))
}

func (r *streamRegistry) add(s *streamSession) {
	r.mu.Lock()
	r.sessions[s.id] = s
	r.mu.Unlock()
}

func (r *streamRegistry) get(owner, id string) (*streamSession, error) {
	r.mu.Lock()
	s, ok := r.sessions[id]
	r.mu.Unlock()
	if !ok || s.owner != owner {
		return nil, ErrStreamNotFound
	}
	return s, nil
}

func (r *streamRegistry) remove(id string) (*streamSession, bool) {
	r.mu.Lock()
	s, ok := r.sessions[id]
	if ok {
		delete(r.sessions, id)
	}
	r.mu.Unlock()
	return s, ok
}

// reapLoop 周期性清理空闲超时的会话。
func (r *streamRegistry) reapLoop() {
	t := time.NewTicker(streamSweepEvery)
	defer t.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-t.C:
			r.reap()
		}
	}
}

func (r *streamRegistry) reap() {
	now := time.Now()
	var expired []*streamSession
	r.mu.Lock()
	for id, s := range r.sessions {
		s.mu.Lock()
		idle := now.Sub(s.last)
		done := s.done || s.closed
		s.mu.Unlock()
		if done || idle > streamIdleTTL {
			expired = append(expired, s)
			delete(r.sessions, id)
		}
	}
	r.mu.Unlock()
	for _, s := range expired {
		s.close()
	}
}

func (r *streamRegistry) closeAll() {
	r.stopOnce.Do(func() { close(r.stop) })
	r.mu.Lock()
	list := make([]*streamSession, 0, len(r.sessions))
	for id, s := range r.sessions {
		list = append(list, s)
		delete(r.sessions, id)
	}
	r.mu.Unlock()
	for _, s := range list {
		s.close()
	}
}

// StreamStart 开局一次流式查询，返回会话 ID 与首块数据。
// owner 传原始连接 ID（路径参数），用于后续 fetch 校验。
// limit>0 时限制累计返回行数；chunk<=0 时用 StreamDefaultChunk。
func (r *streamRegistry) countByOwner(owner string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.sessions {
		if s.owner == owner {
			n++
		}
	}
	return n
}

// StreamStart 开局一次流式查询，返回会话 ID 与首块数据。
// owner 传原始连接 ID（路径参数），用于后续 fetch 校验。
// limit>0 时限制累计返回行数；chunk<=0 时用 StreamDefaultChunk。
func (e *Executor) StreamStart(ctx context.Context, cfg *conn.ConnConfig, owner, query string, limit, chunk int, database ...string) (*StreamChunk, error) {
	if chunk <= 0 {
		chunk = StreamDefaultChunk
	}
	if chunk > StreamMaxChunk {
		chunk = StreamMaxChunk
	}
	if n := e.streams.countByOwner(owner); n >= streamMaxPerConn {
		return nil, ErrTooManyStreams
	}
	// 游标要跨多个 HTTP 请求存活，所以不能挂在请求 ctx 上（请求一结束就被取消）。
	// 但也不能无限活着：会话自带可取消的独立 ctx，语句最长只跑到 statementTimeout，
	// 客户端消失后由空闲 TTL 回收；显式关闭或到点时都会 cancel 掉服务端语句。
	var sctx context.Context
	var cancel context.CancelFunc
	// 父 ctx 用 WithoutCancel 剥掉「请求结束即取消」，保留其中的 value（日志/追踪），
	// 再叠上语句超时作为会话硬上限。
	base := context.WithoutCancel(ctx)
	if d := StatementTimeout(); d > 0 {
		sctx, cancel = context.WithTimeout(base, d)
	} else {
		sctx, cancel = context.WithCancel(base)
	}

	q, release, err := e.session(sctx, cfg, database)
	if err != nil {
		cancel()
		return nil, err
	}
	start := time.Now()
	rows, err := q.QueryContext(sctx, query)
	if err != nil {
		// ClickHouse 的 DDL / INSERT 在 QueryContext 上直接返回 io.EOF：语句**已经执行成功**，
		// 只是不产生数据块。这里只回一个空且已完成的块，绝不能再跑一遍。
		if errors.Is(err, io.EOF) {
			cancel()
			release()
			return &StreamChunk{
				Columns:   []Column{},
				Rows:      [][]any{},
				RowCount:  0,
				Fetched:   0,
				Done:      true,
				ElapsedMs: time.Since(start).Milliseconds(),
			}, nil
		}
		cancel()
		release()
		return nil, err
	}
	cols, err := rows.Columns()
	if err != nil {
		_ = rows.Close()
		cancel()
		release()
		return nil, err
	}
	types, _ := rows.ColumnTypes()
	columns := make([]Column, len(cols))
	for i, c := range cols {
		typ := ""
		if i < len(types) {
			typ = types[i].DatabaseTypeName()
		}
		columns[i] = Column{Name: c, Type: typ}
	}

	s := &streamSession{
		id:      e.streams.nextID(),
		owner:   owner,
		columns: columns,
		rows:    rows,
		release: release,
		cancel:  cancel,
		limit:   limit,
	}
	s.last = time.Now()
	e.streams.add(s)

	first, err := s.read(chunk)
	if err != nil {
		e.streams.remove(s.id)
		s.close()
		return nil, err
	}
	s.mu.Lock()
	s.elapsed = time.Since(start)
	s.mu.Unlock()

	first.QueryID = s.id
	first.Columns = columns
	first.ElapsedMs = s.elapsed.Milliseconds()
	if first.Done {
		e.streams.remove(s.id)
	}
	return first, nil
}

// StreamFetch 从已有会话继续取一块数据。
func (e *Executor) StreamFetch(owner, queryID string, max int) (*StreamChunk, error) {
	if max <= 0 {
		max = StreamDefaultChunk
	}
	if max > StreamMaxChunk {
		max = StreamMaxChunk
	}
	s, err := e.streams.get(owner, queryID)
	if err != nil {
		return nil, err
	}
	c, err := s.read(max)
	if err != nil {
		return nil, err
	}
	c.QueryID = s.id
	if c.Done {
		e.streams.remove(s.id)
	}
	return c, nil
}

// StreamClose 显式关闭会话（用户切换结果面板 / 关闭标签页时调用）。
func (e *Executor) StreamClose(owner, queryID string) error {
	s, ok := e.streams.remove(queryID)
	if !ok || s.owner != owner {
		return ErrStreamNotFound
	}
	s.close()
	return nil
}

// StreamStats 返回当前存活的会话数（诊断用）。
func (e *Executor) StreamStats() int {
	e.streams.mu.Lock()
	defer e.streams.mu.Unlock()
	return len(e.streams.sessions)
}