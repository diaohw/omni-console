// Package sqlexec 提供数据库 SQL 执行引擎：结果集查询、DML 执行与元数据浏览。
package sqlexec

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/idle"
)

// endOfRows 把「语句本来就不返回结果集」时驱动给出的 io.EOF 视为正常结束，
// 其它错误照旧上抛。
func endOfRows(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// statementTimeout 单条 SQL 的执行时长上限，0 表示不限。
// 由启动配置 [runtime] statement_timeout_seconds 写入；用原子变量是因为
// 设置页切换配置时可能在请求处理中途改它。
var statementTimeout atomic.Int64

// SetStatementTimeout 设置语句超时。
func SetStatementTimeout(d time.Duration) {
	if d < 0 {
		d = 0
	}
	statementTimeout.Store(int64(d))
}

// StatementTimeout 返回当前语句超时（0 表示不限）。
func StatementTimeout() time.Duration {
	return time.Duration(statementTimeout.Load())
}

// stmtCtx 在调用方的 ctx 上叠一层语句超时。
// 请求侧 ctx 只反映「客户端还在不在」，这里再加一道「语句最多跑多久」，
// 避免客户端断连后语句仍占着独占连接与数据库资源。
func stmtCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if d := StatementTimeout(); d > 0 {
		return context.WithTimeout(ctx, d)
	}
	return ctx, func() {}
}

// execWithoutResult 处理 clickhouse-go 的一个坑：对 DDL / INSERT 这类不产生数据块的语句，
// QueryContext 会直接返回 io.EOF —— 语句其实**已经在服务端执行成功**，但接口却回 500 {"error":"EOF"}。
//
// 关键：不能退回 ExecContext 再跑一遍，那会把 DDL/INSERT 执行两次
// （表现为「Table already exists」或数据写重）。这里只把 EOF 解释成「没有结果集」，
// 返回 0 行结果；其它错误照旧上抛。
func execWithoutResult(start time.Time) (*ResultSet, error) {
	return &ResultSet{
		Columns:   []Column{},
		Rows:      [][]any{},
		RowCount:  0,
		ElapsedMs: time.Since(start).Milliseconds(),
	}, nil
}

// Column 结果集列信息。
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// ResultSet 查询结果集。
type ResultSet struct {
	Columns   []Column `json:"columns"`
	Rows      [][]any  `json:"rows"`
	RowCount  int      `json:"rowCount"`
	ElapsedMs int64    `json:"elapsedMs"`
}

// ExecResult 非查询语句执行结果。
type ExecResult struct {
	Affected  int64 `json:"affected"`
	ElapsedMs int64 `json:"elapsedMs"`
}

// Executor SQL 执行引擎，按连接 ID 缓存底层连接池。
// 引擎是单例、被多个 HTTP 请求并发调用，因此缓存表必须加锁。
type Executor struct {
	mu       sync.RWMutex
	dbs      map[string]*sql.DB
	dialects map[string]dialect.Dialect
	tunnel   func(cfg *conn.ConnConfig, target string) (string, error)
	streams  *streamRegistry
}

// NewExecutor 构造执行引擎。tunnel 为可选 SSH 隧道函数。
func NewExecutor(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Executor {
	e := &Executor{
		dbs:      map[string]*sql.DB{},
		dialects: map[string]dialect.Dialect{},
		tunnel:   tunnel,
		streams:  newStreamRegistry(),
	}
	go e.streams.reapLoop()
	return e
}

// GetDB 获取（或建立并缓存）指定连接的 *sql.DB。ID 为空时直接建立、不缓存。
func (e *Executor) GetDB(cfg *conn.ConnConfig) (*sql.DB, error) {
	if cfg.ID != "" {
		e.mu.RLock()
		db, ok := e.dbs[cfg.ID]
		e.mu.RUnlock()
		if ok {
			idle.Touch(idleKey(cfg.ID))
			if cfg.SSHHost != "" && e.tunnel != nil {
				_, _ = e.resolveConfig(cfg)
			}
			return db, nil
		}
	}
	openCfg, err := e.resolveConfig(cfg)
	if err != nil {
		return nil, err
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	db, err := d.Open(openCfg)
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return db, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// 并发首连时可能已被其它请求写入，复用已存在的池，关掉本次多余连接
	if cached, ok := e.dbs[cfg.ID]; ok {
		_ = db.Close()
		idle.Touch(idleKey(cfg.ID))
		if cfg.SSHHost != "" && e.tunnel != nil {
			_, _ = e.resolveConfig(cfg)
		}
		return cached, nil
	}
	e.dbs[cfg.ID] = db
	e.dialects[cfg.ID] = d
	// 登记空闲回收：工作台关闭后不再有查询，超时由 janitor 关闭连接池
	id := cfg.ID
	idle.Track(idleKey(id), func() error {
		e.Invalidate(id)
		return nil
	})
	return db, nil
}

// idleKey 空闲登记表的键，跨域共用一张表，用域名做前缀。
func idleKey(id string) string { return "sql:" + id }

// resolveConfig 若配置了 SSH 跳板机，则建立隧道并返回指向隧道本地端口的配置副本。
func (e *Executor) resolveConfig(cfg *conn.ConnConfig) (*conn.ConnConfig, error) {
	if cfg.SSHHost == "" || e.tunnel == nil {
		return cfg, nil
	}
	localAddr, err := e.tunnel(cfg, cfg.Address())
	if err != nil {
		return nil, err
	}
	host, portStr, err := net.SplitHostPort(localAddr)
	if err != nil {
		return nil, err
	}
	port, _ := strconv.Atoi(portStr)
	cp := *cfg
	cp.Host = host
	cp.Port = port
	return &cp, nil
}

// execer 抽象 *sql.DB 与 *sql.Conn 的共同能力。
type execer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// readOnlySessionStmt 返回把当前会话置为只读的语句；方言不支持时返回空串。
// PostgreSQL 的 default_transaction_read_only 对本会话后续每个隐式事务生效，
// MySQL 的 SET SESSION TRANSACTION READ ONLY 同样作用于后续事务（autocommit 下即每条语句）。
func readOnlySessionStmt(t conn.ConnType) string {
	switch t {
	case conn.TypePostgres:
		return "SET default_transaction_read_only = on"
	case conn.TypeMySQL:
		return "SET SESSION TRANSACTION READ ONLY"
	}
	return ""
}

// writableSessionStmt 是上面那句的逆操作，用于两处：
//  1. 只读会话归还连接池前的复位；
//  2. 解锁（X-Omni-Unlock）后的请求显式把会话改回可写。
//
// 只读是会话级状态，一旦被写进池里的物理连接，后续任何借用者都会继承，
// 表现就是「API 层已经放行、数据库仍报 read-only transaction」。
func writableSessionStmt(t conn.ConnType) string {
	switch t {
	case conn.TypePostgres:
		return "SET default_transaction_read_only = off"
	case conn.TypeMySQL:
		return "SET SESSION TRANSACTION READ WRITE"
	}
	return ""
}

// readOnlySession 为只读连接建立独占连接并置为只读会话，作为策略层之外的第二道闸：
// 即使 SQL 文本看上去像查询（自定义函数、视图里的写操作），服务端也会直接报错拒绝。
// 返回 ok=false 表示该方言不支持或设置失败，调用方回落到普通会话（仍受策略层保护）。
func (e *Executor) readOnlySession(ctx context.Context, cfg *conn.ConnConfig, want string) (execer, func(), bool) {
	return e.modeSession(ctx, cfg, want, readOnlySessionStmt(cfg.Type))
}

// writableSession 为解锁后的请求建立独占连接并显式置为可写会话，
// 清掉连接池里可能残留的只读标记。
func (e *Executor) writableSession(ctx context.Context, cfg *conn.ConnConfig, want string) (execer, func(), bool) {
	return e.modeSession(ctx, cfg, want, writableSessionStmt(cfg.Type))
}

// modeSession 建立独占连接、切库/切模式，然后执行一句会话级状态语句（stmt）。
// cleanup 必须把状态复位再归还池：不复位会把「只读」写回连接池，污染后续请求。
func (e *Executor) modeSession(ctx context.Context, cfg *conn.ConnConfig, want, stmt string) (execer, func(), bool) {
	if stmt == "" {
		return nil, nil, false
	}
	base := cfg
	// PG 的库绑定在连接上：指定了别的库时用带目标库的独立句柄（与 session 的处理保持一致）
	if want != "" && want != cfg.Database && cfg.Category == conn.CategoryDatabase && cfg.Type == conn.TypePostgres {
		cp := *cfg
		cp.Database = want
		cp.ID = cfg.ID + "#" + want
		base = &cp
	}
	db, err := e.GetDB(base)
	if err != nil {
		return nil, nil, false
	}
	c, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, false
	}
	// 先切库/模式，再设会话状态：只读会话里无法执行 USE / SET search_path 之外的状态变更
	var setup []string
	switch cfg.Type {
	case conn.TypePostgres:
		if cfg.Schema != "" {
			setup = append(setup, `SET search_path TO "`+strings.ReplaceAll(cfg.Schema, `"`, `""`)+`"`)
		}
	case conn.TypeMySQL:
		if want != "" && want != cfg.Database {
			setup = append(setup, "USE `"+strings.ReplaceAll(want, "`", "``")+"`")
		}
	}
	setup = append(setup, stmt)
	for _, s := range setup {
		if _, uerr := c.ExecContext(ctx, s); uerr != nil {
			_ = c.Close()
			return nil, nil, false
		}
	}
	return c, func() { e.releaseSession(c, cfg.Type) }, true
}

// releaseSession 在归还连接池前把会话状态复位。
// 复位用脱离取消的 ctx：请求已经结束/超时也要把状态清掉，否则脏连接会留在池里。
func (e *Executor) releaseSession(c *sql.Conn, typ conn.ConnType) {
	reset := writableSessionStmt(typ)
	if reset == "" {
		_ = c.Close()
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 3*time.Second)
	defer cancel()
	if _, err := c.ExecContext(rctx, reset); err != nil {
		// 复位不了就丢掉这条物理连接，绝不把脏会话还回池
		_ = c.Raw(func(any) error { return driver.ErrBadConn })
	}
	_ = c.Close()
}

// session 返回用于执行 SQL 的会话。若连接未设默认库而指定了 database，
// 则独占一条连接并执行 USE（MySQL 系），使未限定库名的 SQL 能正常执行。
// database 为变参，保持对既有调用方的向后兼容。
func (e *Executor) session(ctx context.Context, cfg *conn.ConnConfig, database []string) (execer, func(), error) {
	db, err := e.GetDB(cfg)
	if err != nil {
		return nil, nil, err
	}

	want := ""
	if len(database) > 0 {
		want = database[0]
	}

	// 只读连接：在数据库侧再兜一层。策略层只能看 SQL 文本，自定义函数、视图内的写操作
	// 都判断不出来，所以把会话置为只读，让服务端拒绝一切写入（PG/MySQL）。
	// 达梦与 ClickHouse 没有可靠的会话级只读，仍由策略层兜底。
	// 用户显式解锁（X-Omni-Unlock）后调用方会把 cfg.ReadOnly 置 false 并打上 ForceWritable，
	// 走到这里。此时必须显式把会话改回可写：池里可能残留着上次只读会话留下的
	// default_transaction_read_only，不清掉数据库会以只读事务拒绝写入（PG 25006）。
	if !cfg.ReadOnly && cfg.ForceWritable {
		if c, cleanup, ok := e.writableSession(ctx, cfg, want); ok {
			return c, cleanup, nil
		}
	}

	if cfg.ReadOnly {
		if c, cleanup, ok := e.readOnlySession(ctx, cfg, want); ok {
			return c, cleanup, nil
		}
	}

	// 需要「换库」的方言：PostgreSQL 与 ClickHouse 都无法在会话里切换数据库
	// （PG 的连接与库绑定；CH 的 HTTP 协议无会话状态、原生协议也无法保证下一条语句
	// 落回同一条连接），因此为目标库建立带默认库（Auth.Database）的独立连接句柄。
	// 达梦的 database 位传的是模式名（走下面的 SET SCHEMA），MySQL 用 USE，都不进这里。
	if want != "" && want != cfg.Database && cfg.Category == conn.CategoryDatabase {
		switch cfg.Type {
		case conn.TypePostgres:
			// 独立缓存键，跨库查询复用同一个池（与 Tables/ListSchemas 走的 dialectDBFor 一致）
			cp := *cfg
			cp.Database = want
			cp.ID = cfg.ID + "#" + want
			pdb, perr := e.GetDB(&cp)
			if perr != nil {
				return nil, nil, perr
			}
			// 新连接用的是服务端默认 search_path（"$user", public）：连接配置指定了模式就切过去，
			// 否则保持默认，裸表名才会命中 public。
			if cfg.Schema != "" {
				if c, cerr := pdb.Conn(ctx); cerr == nil {
					sp := `SET search_path TO "` + strings.ReplaceAll(cfg.Schema, `"`, `""`) + `"`
					if _, uerr := c.ExecContext(ctx, sp); uerr == nil {
						return c, func() { _ = c.Close() }, nil
					}
					_ = c.Close()
				}
			}
			return pdb, func() {}, nil
		case conn.TypeClickHouse:
			cp := *cfg
			cp.ID = ""
			cp.Database = want
			openCfg, rerr := e.resolveConfig(&cp)
			if rerr != nil {
				return nil, nil, rerr
			}
			d, derr := dialect.MustGet(cfg.Type)
			if derr != nil {
				return nil, nil, derr
			}
			tdb, oerr := d.Open(openCfg)
			if oerr != nil {
				return nil, nil, fmt.Errorf("连接数据库 %q 失败：%w", want, oerr)
			}
			return tdb, func() { _ = tdb.Close() }, nil
		}
	}

	// 模式（PostgreSQL schema / 达梦模式）：绑定单连接后切默认模式，
	// 这样 SQL 里的裸表名（无模式前缀）也能命中目标模式。
	if cfg.Schema != "" && (cfg.Type == conn.TypePostgres || cfg.Type == conn.TypeDM) {
		if c, cerr := db.Conn(ctx); cerr == nil {
			var stmt string
			if cfg.Type == conn.TypeDM {
				stmt = `SET SCHEMA "` + strings.ReplaceAll(cfg.Schema, `"`, `""`) + `"`
			} else {
				stmt = `SET search_path TO "` + strings.ReplaceAll(cfg.Schema, `"`, `""`) + `"`
			}
			if _, uerr := c.ExecContext(ctx, stmt); uerr == nil {
				return c, func() { _ = c.Close() }, nil
			}
			_ = c.Close()
		}
	}

	if want == "" || want == cfg.Database || cfg.Category != conn.CategoryDatabase {
		return db, func() {}, nil
	}
	c, err := db.Conn(ctx)
	if err != nil {
		return db, func() {}, nil
	}
	var use string
	switch cfg.Type {
	case conn.TypeDM:
		// 达梦没有「切库」，database 位传过来的是模式名
		use = `SET SCHEMA "` + strings.ReplaceAll(want, `"`, `""`) + `"`
	default:
		// MySQL 系：独占一条连接后 USE，使未限定库名的 SQL 生效。
		// PostgreSQL 不会走到这里（上面已按目标库新开连接，绝不能用库名去 SET search_path）。
		use = "USE `" + strings.ReplaceAll(want, "`", "``") + "`"
	}
	if _, err := c.ExecContext(ctx, use); err != nil {
		_ = c.Close()
		return db, func() {}, nil
	}
	return c, func() { _ = c.Close() }, nil
}

// Query 执行查询并返回结果集，limit>0 时限制返回行数。
// database 为可选的目标库（用于切换到该库执行：PG/ClickHouse 新开连接、MySQL USE、达梦 SET SCHEMA）。
func (e *Executor) Query(ctx context.Context, cfg *conn.ConnConfig, query string, limit int, database ...string) (*ResultSet, error) {
	ctx, cancel := stmtCtx(ctx)
	defer cancel()
	q, cleanup, err := e.session(ctx, cfg, database)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	start := time.Now()
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		// ClickHouse 对 DDL / INSERT 会以 io.EOF 结束 QueryContext（语句已生效，不产生数据块），
		// 这里直接按 0 行结果返回，绝不重跑；其它驱动的错误照旧上抛。
		if errors.Is(err, io.EOF) {
			return execWithoutResult(start)
		}
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	colTypes, _ := rows.ColumnTypes()

	result := &ResultSet{Columns: make([]Column, len(cols)), Rows: [][]any{}}
	for i, c := range cols {
		typ := ""
		if i < len(colTypes) {
			typ = colTypes[i].DatabaseTypeName()
		}
		result.Columns[i] = Column{Name: c, Type: typ}
	}

	for rows.Next() {
		if limit > 0 && len(result.Rows) >= limit {
			break
		}
		row, err := scanRow(rows, len(cols))
		if err != nil {
			return nil, err
		}
		result.Rows = append(result.Rows, row)
	}
	result.RowCount = len(result.Rows)
	result.ElapsedMs = time.Since(start).Milliseconds()
	return result, endOfRows(rows.Err())
}

// QueryStream 以游标方式逐行回调，不把结果集整体放在内存里（大表导出用）。
// limit>0 时最多回调 limit 行。fn 返回错误会中断并原样返回。
// 返回实际回调行数。
func (e *Executor) QueryStream(
	ctx context.Context,
	cfg *conn.ConnConfig,
	query string,
	limit int,
	fn func(cols []Column, row []any) error,
	database ...string,
) (int64, error) {
	ctx, cancel := stmtCtx(ctx)
	defer cancel()
	q, cleanup, err := e.session(ctx, cfg, database)
	if err != nil {
		return 0, err
	}
	defer cleanup()

	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		// 同 Query：ClickHouse 的 DDL / INSERT 走这里会拿到 io.EOF，语句已执行，
		// 按 0 行结果结束，不能重跑。
		if errors.Is(err, io.EOF) {
			return 0, nil
		}
		return 0, err
	}
	defer rows.Close()

	names, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	colTypes, _ := rows.ColumnTypes()
	cols := make([]Column, len(names))
	for i, c := range names {
		typ := ""
		if i < len(colTypes) {
			typ = colTypes[i].DatabaseTypeName()
		}
		cols[i] = Column{Name: c, Type: typ}
	}

	var n int64
	for rows.Next() {
		if limit > 0 && n >= int64(limit) {
			break
		}
		row, err := scanRow(rows, len(names))
		if err != nil {
			return n, err
		}
		if err := fn(cols, row); err != nil {
			return n, err
		}
		n++
	}
	return n, endOfRows(rows.Err())
}

// Exec 执行 DML/DDL，返回影响行数。
// database 为可选的目标库（连接未设默认库时用于 USE / search_path）。
func (e *Executor) Exec(ctx context.Context, cfg *conn.ConnConfig, query string, database ...string) (*ExecResult, error) {
	ctx, cancel := stmtCtx(ctx)
	defer cancel()
	q, cleanup, err := e.session(ctx, cfg, database)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	start := time.Now()
	res, err := q.ExecContext(ctx, query)
	if err != nil {
		return nil, err
	}
	affected, _ := res.RowsAffected()
	return &ExecResult{Affected: affected, ElapsedMs: time.Since(start).Milliseconds()}, nil
}

// Databases 列出可用数据库。
func (e *Executor) Databases(ctx context.Context, cfg *conn.ConnConfig) ([]string, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Databases(ctx, db)
}

// Schemas 列出 schema（PG 类）。
func (e *Executor) Schemas(ctx context.Context, cfg *conn.ConnConfig) ([]string, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Schemas(ctx, db)
}

// Tables 列出表/视图。
func (e *Executor) Tables(ctx context.Context, cfg *conn.ConnConfig, database string) ([]dialect.TableMeta, error) {
	db, d, err := e.dialectDBFor(cfg, database)
	if err != nil {
		return nil, err
	}
	// PostgreSQL 跨库后查该库全部非系统 schema
	schema := database
	if cfg.Type == conn.TypePostgres {
		schema = ""
	}
	return d.Tables(ctx, db, schema)
}

// Columns 列出表列信息。
func (e *Executor) Columns(ctx context.Context, cfg *conn.ConnConfig, schema, table string) ([]dialect.ColumnMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Columns(ctx, db, dialect.SchemaFor(ctx, d, db, schema), table)
}

// TableDDL 返回建表语句。
// MySQL 用原生 SHOW CREATE TABLE（全保真）；PostgreSQL / 达梦没有等价语句，
// 改用结构化采集重建（比原来实现多了长度、注释、索引、外键与约束）。
func (e *Executor) TableDDL(ctx context.Context, cfg *conn.ConnConfig, schema, table string) (string, error) {
	if cfg.Type == conn.TypePostgres || cfg.Type == conn.TypeDM {
		def, err := e.SnapshotTable(ctx, cfg, schema, table)
		if err != nil {
			return "", err
		}
		return DefinitionToDDL(cfg.Type, def)
	}

	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return "", err
	}
	return d.TableDDL(ctx, db, dialect.SchemaFor(ctx, d, db, schema), table)
}

// MaterializedViews 列出物化视图（PG）。
func (e *Executor) MaterializedViews(ctx context.Context, cfg *conn.ConnConfig, schema string) ([]dialect.TableMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.MaterializedViews(ctx, db, schema)
}

// Views 列出视图。
func (e *Executor) Views(ctx context.Context, cfg *conn.ConnConfig, schema string) ([]dialect.TableMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Views(ctx, db, schema)
}

// Indexes 列出表的索引。
func (e *Executor) Indexes(ctx context.Context, cfg *conn.ConnConfig, schema, table string) ([]dialect.IndexMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Indexes(ctx, db, schema, table)
}

// Procedures 列出存储过程/函数。
func (e *Executor) Procedures(ctx context.Context, cfg *conn.ConnConfig, schema string) ([]dialect.ProcedureMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Procedures(ctx, db, schema)
}

// ForeignKeys 列出表的外键。
func (e *Executor) ForeignKeys(ctx context.Context, cfg *conn.ConnConfig, schema, table string) ([]dialect.ForeignKeyMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.ForeignKeys(ctx, db, schema, table)
}

// Checks 列出表的检查约束。
func (e *Executor) Checks(ctx context.Context, cfg *conn.ConnConfig, schema, table string) ([]dialect.CheckMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Checks(ctx, db, schema, table)
}

// Triggers 列出表的触发器。
func (e *Executor) Triggers(ctx context.Context, cfg *conn.ConnConfig, schema, table string) ([]dialect.TriggerMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Triggers(ctx, db, schema, table)
}

// Stats 返回服务端版本与各库容量统计（元数据，估算）。
func (e *Executor) Stats(ctx context.Context, cfg *conn.ConnConfig) (*dialect.ServerInfo, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Stats(ctx, db, cfg)
}

// dialectDBFor 返回「指定库」的连接与方言。
// PostgreSQL 的连接绑定单库，跨库时克隆配置并以独立缓存键重连；
// MySQL/达梦无此概念，database 即 schema，直接复用原连接。
func (e *Executor) dialectDBFor(cfg *conn.ConnConfig, database string) (*sql.DB, dialect.Dialect, error) {
	if database == "" || database == cfg.Database || cfg.Type != conn.TypePostgres {
		return e.dialectDB(cfg)
	}
	cp := *cfg
	cp.Database = database
	cp.ID = cfg.ID + "#" + database // 独立缓存键，避免覆盖主连接
	db, err := e.GetDB(&cp)
	if err != nil {
		return nil, nil, err
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, nil, err
	}
	return db, d, nil
}

func (e *Executor) dialectDB(cfg *conn.ConnConfig) (*sql.DB, dialect.Dialect, error) {
	db, err := e.GetDB(cfg)
	if err != nil {
		return nil, nil, err
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, nil, err
	}
	return db, d, nil
}

// Invalidate 丢弃某连接的缓存连接池（连接配置被改/删后调用，也用于空闲回收）。
// 未结束的流式会话不受影响，它们自己持有 rows 与专用连接。
func (e *Executor) Invalidate(id string) {
	if id == "" {
		return
	}
	e.mu.Lock()
	db, ok := e.dbs[id]
	delete(e.dbs, id)
	delete(e.dialects, id)
	e.mu.Unlock()
	idle.Drop(idleKey(id))
	if ok && db != nil {
		_ = db.Close()
	}
}

// Close 关闭所有缓存的连接池与未结束的流式查询会话。
func (e *Executor) Close() {
	if e.streams != nil {
		e.streams.closeAll()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, db := range e.dbs {
		_ = db.Close()
	}
	e.dbs = map[string]*sql.DB{}
	e.dialects = map[string]dialect.Dialect{}
}

// scanRow 读取一行并归一化为 JSON 友好类型。
func scanRow(rows *sql.Rows, n int) ([]any, error) {
	values := make([]any, n)
	ptrs := make([]any, n)
	for i := range values {
		ptrs[i] = &values[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	row := make([]any, n)
	for i, v := range values {
		row[i] = normalize(v)
	}
	return row, nil
}

// JSMaxSafeInt 是 JSON 数字在浏览器里能精确表示的上界（Number.MAX_SAFE_INTEGER）。
// 超过它就转成字符串：否则前端 JSON.parse 之后末几位会被截断
// （达梦 NUMBER(19) 的主键 ID、MySQL BIGINT 雪花 ID 都会踩到）。
const JSMaxSafeInt = 1 << 53

// normalize 将驱动返回的值归一化为 JSON 友好类型。
func normalize(v any) any {
	switch t := v.(type) {
	case []byte:
		return string(t)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	case nil:
		return nil
	case int64:
		if t > JSMaxSafeInt || t < -JSMaxSafeInt {
			return strconv.FormatInt(t, 10)
		}
		return t
	case uint64:
		if t > JSMaxSafeInt {
			return strconv.FormatUint(t, 10)
		}
		return t
	case int:
		if t > JSMaxSafeInt || t < -JSMaxSafeInt {
			return strconv.FormatInt(int64(t), 10)
		}
		return t
	default:
		return v
	}
}
