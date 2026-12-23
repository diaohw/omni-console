package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/sqlexec"
	"omni-console/engine/internal/store"
)

/* ------------------------------------------------------------------ */
/* 转储 SQL 文件：PostgreSQL 序列                                       */
/* ------------------------------------------------------------------ */

// writePGSequences 把模式下的 SEQUENCE 先建成，保证随后的 serial 列 DDL 能落地。
// 序列已存在时用 IF NOT EXISTS 跳过，并用 setval 把游标推到导出时的值。
func writePGSequences(ctx context.Context, h *DatabaseHandler, bw *bufio.Writer,
	cfg *conn.ConnConfig, schema string) {
	s := schema
	if s == "" {
		s = "public"
	}
	q := "SELECT sequencename, last_value, increment_by, min_value, max_value, start_value, cache_size" +
		" FROM pg_sequences WHERE schemaname = '" + strings.ReplaceAll(s, "'", "''") + "' ORDER BY sequencename"
	res, err := h.exec.Query(ctx, cfg, q, 0)
	if err != nil || res == nil || res.RowCount == 0 {
		return
	}
	bw.WriteString("-- ----------------------------\n-- Sequences\n-- ----------------------------\n")
	for _, row := range res.Rows {
		if len(row) < 7 {
			continue
		}
		name := fmt.Sprint(row[0])
		ref := `"` + strings.ReplaceAll(s, `"`, `""`) + `"."` + strings.ReplaceAll(name, `"`, `""`) + `"`
		fmt.Fprintf(bw, "CREATE SEQUENCE IF NOT EXISTS %s INCREMENT BY %s MINVALUE %s MAXVALUE %s START WITH %s CACHE %s;\n",
			ref, fmt.Sprint(row[2]), fmt.Sprint(row[3]), fmt.Sprint(row[4]),
			fmt.Sprint(row[5]), fmt.Sprint(row[6]))
		if row[1] != nil {
			fmt.Fprintf(bw, "SELECT setval('%s', %s, true);\n",
				strings.ReplaceAll(ref, "'", "''"), fmt.Sprint(row[1]))
		}
	}
	bw.WriteString("\n")
}

/* ------------------------------------------------------------------ */
/* 转储 SQL 文件（Navicat 式「导出整个库/多张表」）                     */
/* ------------------------------------------------------------------ */

type exportSQLReq struct {
	// Database 目标库；留空表示用连接默认库
	Database string `json:"database"`
	// Schema 表所在模式；MySQL / ClickHouse / 达梦留空（与库同名）
	Schema string `json:"schema"`
	// Tables 要导出的表；留空表示导出该库（模式）下全部表
	Tables []string `json:"tables"`
	// Structure / Data 结构、数据开关（默认都开）
	Structure bool `json:"structure"`
	Data      bool `json:"data"`
	// DropTable 在 CREATE 前加 DROP TABLE IF EXISTS
	DropTable bool `json:"dropTable"`
	// CreateDatabase 在文件头加 CREATE DATABASE IF NOT EXISTS
	CreateDatabase bool `json:"createDatabase"`
	// BatchRows 每条 INSERT 合并的行数（默认 100）
	BatchRows int `json:"batchRows"`
	// MaxRows 每张表最多导出行数，0 = 不限
	MaxRows int `json:"maxRows"`
	// InsertMode 数据行写法：batch（默认，每条 INSERT 合并 BatchRows 行）
	// row = 每条记录一条 INSERT、独占一行（Navicat 的「一条记录一条 INSERT」）
	InsertMode string `json:"insertMode"`
	// TaskID 进度通道标识；带上则可通过 /transfer/progress 订阅实时进度
	TaskID string `json:"taskId"`
	// SavePath 直接落盘路径（桌面端原生保存）：非空时引擎把转储写进该文件，
	// 响应体改成一段 JSON 统计，不再把文件内容经 HTTP 回传。
	// 桌面壳（Tauri）用它做到「GB 级转储不进 WebView 内存」。
	SavePath string `json:"savePath"`
}

// exportSQLFileResult 是 savePath 模式下的响应体（流式模式不返回 JSON）。
type exportSQLFileResult struct {
	Path    string   `json:"path"`
	Bytes   int64    `json:"bytes"`
	Tables  int      `json:"tables"`
	Rows    int64    `json:"rows"`
	Elapsed int64    `json:"elapsedMs"`
	Failed  []string `json:"failed"`
}

// exportSQL 把指定库（模式）下的表结构与数据导出成 .sql 文件。
// 流式写出，避免整库转储时占满内存；结构走方言的 TableDDL，数据走 SELECT * + 多行 INSERT。
func (h *DatabaseHandler) exportSQL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req exportSQLReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	dbName := req.Database
	if dbName == "" {
		dbName = cfg.Database
	}
	schema := req.Schema
	if schema == "" {
		schema = defaultSchemaFor(cfg.Type, dbName)
	}
	if req.BatchRows <= 0 {
		req.BatchRows = 100
	}
	if !req.Structure && !req.Data {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("请至少选择「结构」或「数据」"))
		return
	}

	// 库级导出：PostgreSQL 需要连到目标库，其余方言由 session 里的 USE 处理
	if dbName != "" && cfg.Type == conn.TypePostgres && cfg.Database != dbName {
		cp := *cfg
		cp.Database = dbName
		cp.ID = cfg.ID + "#" + dbName
		cfg = &cp
	}

	tables := req.Tables
	if len(tables) == 0 {
		// 注意：Tables 的第二参是「库」而不是「模式」，PG 会拿它去连目标库；
		// 传 schema 会被当成库名（database "public" does not exist）。
		// 达梦反过来：表挂在模式里，传库名会把 SYSDBA 的 ## 系统表也带出来。
		listArg := dbName
		if cfg.Type == conn.TypeDM && schema != "" {
			listArg = schema
		}
		list, err := h.exec.Tables(r.Context(), cfg, listArg)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		for _, t := range list {
			tables = append(tables, t.Name)
		}
	}
	if len(tables) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("该库下没有可导出的表"))
		return
	}

	name := dbName
	if name == "" {
		name = schema
	}
	if name == "" {
		name = "export"
	}
	fileName := fmt.Sprintf("%s_%s.sql", sanitizeFileName(name), time.Now().Format("20060102_150405"))

	// 两种输出方式：
	//  - 默认：流式写 HTTP 响应，浏览器边收边落盘
	//  - savePath：引擎自己写文件（桌面端原生保存），响应体只回统计，
	//    GB 级转储连 WebView 都不经过，内存占用与文件大小无关
	var fileOut *os.File
	var out io.Writer = w
	if req.SavePath != "" {
		if dir := filepath.Dir(req.SavePath); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("无法创建目录 %s：%w", dir, err))
				return
			}
		}
		f, err := os.Create(req.SavePath)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("无法写入 %s：%w", req.SavePath, err))
			return
		}
		fileOut = f
		out = f
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))
		w.Header().Set("X-Export-Tables", fmt.Sprint(len(tables)))
		w.WriteHeader(http.StatusOK)
	}
	startedAt := time.Now()

	// 进度旁路：浏览器无法从「下载流」里拿到进度，所以单独登记一个任务快照，
	// 前端用 taskId 订阅 /transfer/progress 拿实时进度。
	sink := newProgressSink(req.TaskID, "export", 0)
	finishErr := ""
	defer func() { sink.Finish(finishErr) }()
	sink.Update(func(p *TransferProgress) {
		p.Stage = "准备导出"
		p.TableTotal = len(tables)
	})

	cw := &countingWriter{w: out}
	bw := bufio.NewWriterSize(cw, 64*1024)
	defer func() {
		if fileOut == nil {
			_ = bw.Flush()
		}
	}()

	// 估算总行数（只读系统表，很快）：没有它就只剩「第几张表」这种粗粒度进度，
	// 单表千万行导出会长时间停在 0%。估算失败也不影响导出，前端会退化到按表计进度。
	if req.Data {
		sink.Update(func(p *TransferProgress) { p.Stage = "统计行数" })
		var est int64
		for _, t := range tables {
			est += estimateTableRows(r.Context(), h, cfg, schema, t)
		}
		sink.Update(func(p *TransferProgress) { p.TotalRows = est })
	}

	mode := "结构与数据"
	switch {
	case req.Structure && !req.Data:
		mode = "仅结构"
	case !req.Structure && req.Data:
		mode = "仅数据"
	}
	fmt.Fprintf(bw, "-- Omni Console SQL dump\n-- 连接: %s (%s)\n-- 数据库: %s\n", cfg.Name, cfg.Type, dbName)
	if schema != "" && schema != dbName {
		fmt.Fprintf(bw, "-- 模式: %s\n", schema)
	}
	fmt.Fprintf(bw, "-- 时间: %s\n-- 内容: %s，共 %d 张表\n", time.Now().Format("2006-01-02 15:04:05"), mode, len(tables))
	switch cfg.Type {
	case conn.TypeMySQL:
		bw.WriteString("SET NAMES utf8mb4;\nSET FOREIGN_KEY_CHECKS = 0;\n")
		bw.WriteString("SET SQL_MODE = 'NO_AUTO_VALUE_ON_ZERO';\n\n")
	case conn.TypePostgres:
		bw.WriteString("SET client_encoding = 'UTF8';\nSET standard_conforming_strings = on;\n\n")
	}
	if req.CreateDatabase && dbName != "" {
		fmt.Fprintf(bw, "CREATE DATABASE IF NOT EXISTS %s;\n\n", d.EscapeIdent(dbName))
	}
	// PG 的 serial 列在 DDL 里写成 nextval('x_id_seq'::regclass)，
	// 目标库没有对应 SEQUENCE 会直接建表失败，因此结构导出前先补序列。
	if req.Structure && cfg.Type == conn.TypePostgres {
		writePGSequences(r.Context(), h, bw, cfg, schema)
	}

	const maxReportedErrors = 20
	var totalRows int64
	var failedTables []string
	var deferredFKs []string
	for ti, table := range tables {
		tbl := table
		ref := qualifyTable(d, schema, table)
		sink.Update(func(p *TransferProgress) {
			p.Table = tbl
			p.TableIndex = ti + 1
			p.Stage = "导出表结构"
		})
		fmt.Fprintf(bw, "-- ----------------------------\n-- Table structure for %s\n-- ----------------------------\n", table)

		if req.Structure {
			ddl, err := h.exec.TableDDL(r.Context(), cfg, schema, table)
			if err != nil {
				fmt.Fprintf(bw, "-- 导出结构失败: %v\n\n", err)
				failedTables = append(failedTables, table+"（结构）")
				continue
			}
			// DROP 同样不能带库名：否则把转储导入到别的库时，会去删源库的表
			dropRef := ref
			if cfg.Type == conn.TypeMySQL || cfg.Type == conn.TypeClickHouse || cfg.Type == conn.TypeDM {
				dropRef = d.EscapeIdent(table)
			}
			if req.DropTable {
				fmt.Fprintf(bw, "DROP TABLE IF EXISTS %s;\n", dropRef)
			}
			// MySQL / ClickHouse / 达梦 的 DDL 里带库名或模式名，跨库导入会写错位置；
			// 与 Navicat 一致按不含库名的写法落盘，导入时由目标库决定位置。
			ddl = unqualifyDDL(ddl, d, schema, table, cfg.Type)
			// 外键 ALTER 挪到文件末尾：表按名字排序，被引用的表可能还没建出来
			for _, stmt := range splitSQLStatements(ddl, cfg.Type) {
				up := strings.ToUpper(strings.TrimSpace(stmt))
				if strings.HasPrefix(up, "ALTER TABLE") && strings.Contains(up, "FOREIGN KEY") {
					deferredFKs = append(deferredFKs, stmt)
					continue
				}
				bw.WriteString(strings.TrimRight(strings.TrimSpace(stmt), ";"))
				bw.WriteString(";\n")
			}
			bw.WriteString("\n")
		}

		if req.Data {
			sink.Update(func(p *TransferProgress) { p.Stage = "导出表数据" })
			q := "SELECT * FROM " + ref
			if req.MaxRows > 0 {
				q = d.Paginate(q, 0, req.MaxRows)
			}
			// 流式导出：游标逐行取、逐行写盘，内存占用与表大小无关。
			// （以前是先 Query 把整表读进 [][]any 再分批拼 INSERT，百万级表要吃几个 GB）
			rowMode := req.InsertMode == "row"
			batchSize := req.BatchRows
			if rowMode {
				batchSize = 1
			}
			var (
				insertRef  string
				colList    string
				identityOn bool
				pending    int
				flushed    int
				tableRows  int64
			)
			n, err := h.exec.QueryStream(r.Context(), cfg, q, req.MaxRows,
				func(cols []sqlexec.Column, row []any) error {
					if insertRef == "" {
						// 首行时列信息才齐：此时再决定列清单、目标表引用与达梦自增开关
						names := make([]string, len(cols))
						quoted := make([]string, len(cols))
						for i, c := range cols {
							names[i] = c.Name
							quoted[i] = d.EscapeIdent(c.Name)
						}
						colList = strings.Join(quoted, ", ")
						// INSERT 按不含库名写，跨库导入时才不会写到源库
						insertRef = ref
						if cfg.Type == conn.TypeMySQL || cfg.Type == conn.TypeClickHouse || cfg.Type == conn.TypeDM {
							insertRef = d.EscapeIdent(table)
						}
						// 达梦的自增列必须显式打开 IDENTITY_INSERT 才能写入原 ID（同 SQL Server）
						if cfg.Type == conn.TypeDM && dmHasIdentity(r.Context(), h, cfg, schema, table, names) {
							fmt.Fprintf(bw, "SET IDENTITY_INSERT %s ON;\n", insertRef)
							identityOn = true
						}
						fmt.Fprintf(bw, "-- Records of %s\n", table)
					}
					if pending == 0 {
						fmt.Fprintf(bw, "INSERT INTO %s (%s) VALUES\n", insertRef, colList)
					}
					bw.WriteString("(")
					for j, v := range row {
						if j > 0 {
							bw.WriteString(", ")
						}
						bw.WriteString(sqlexec.LiteralFor(cfg.Type, v))
					}
					bw.WriteString(")")
					pending++
					if pending >= batchSize {
						bw.WriteString(";\n")
						pending = 0
					} else {
						bw.WriteString(",\n")
					}
					tableRows++
					// 每 200 行刷一次进度：既能看见数字在跳，又不至于每行都抢锁
					if tableRows%200 == 0 {
						rowsNow := totalRows + tableRows
						outNow := cw.n
						sink.Update(func(p *TransferProgress) {
							p.Rows = rowsNow
							p.BytesOut = outNow
						})
					}
					// 每 20 批冲一次：既能及时发现客户端断开，又不至于每行一次系统调用
					flushed++
					if flushed >= batchSize*20 {
						flushed = 0
						return bw.Flush()
					}
					return nil
				}, dbName)
			if pending > 0 {
				bw.WriteString(";\n")
				pending = 0
			}
			if err != nil {
				fmt.Fprintf(bw, "-- 导出数据失败: %v\n\n", err)
				failedTables = append(failedTables, table+"（数据）")
				continue
			}
			if tableRows == 0 {
				fmt.Fprintf(bw, "-- Records of %s: 0\n\n", table)
				continue
			}
			if identityOn {
				fmt.Fprintf(bw, "SET IDENTITY_INSERT %s OFF;\n", insertRef)
			}
			fmt.Fprintf(bw, "-- %d rows exported\n\n", tableRows)
			totalRows += tableRows
			rowsFinal := totalRows
			sink.Update(func(p *TransferProgress) { p.Rows = rowsFinal })
			_ = n
		}
		if err := bw.Flush(); err != nil {
			return
		}
	}

	// 外键统一补在文件末尾：此时所有表都已建好、数据也已写入
	if len(deferredFKs) > 0 {
		bw.WriteString("-- ----------------------------\n-- Foreign keys\n-- ----------------------------\n")
		for _, fk := range deferredFKs {
			bw.WriteString(strings.TrimRight(strings.TrimSpace(fk), ";"))
			bw.WriteString(";\n")
		}
		bw.WriteString("\n")
	}

	switch cfg.Type {
	case conn.TypeMySQL:
		bw.WriteString("SET FOREIGN_KEY_CHECKS = 1;\n")
	}
	if len(failedTables) > maxReportedErrors {
		failedTables = failedTables[:maxReportedErrors]
	}
	if len(failedTables) > 0 {
		fmt.Fprintf(bw, "\n-- omni:export tables=%d rows=%d errors=%d failed=%s\n",
			len(tables), totalRows, len(failedTables), strings.Join(failedTables, "、"))
		finishErr = fmt.Sprintf("%d 张表导出失败：%s", len(failedTables), strings.Join(failedTables, "、"))
	} else {
		fmt.Fprintf(bw, "\n-- omni:export tables=%d rows=%d errors=0\n", len(tables), totalRows)
	}
	_ = bw.Flush()
	finalRows, finalOut := totalRows, cw.n
	sink.Update(func(p *TransferProgress) {
		p.Stage = "完成"
		p.Rows = finalRows
		p.BytesOut = finalOut
		p.TableIndex = len(tables)
		p.Failed = int64(len(failedTables))
	})

	if fileOut != nil {
		// 落盘完成：刷到磁盘再回统计；失败则删掉半截文件，避免留下看似完整的 dump
		if err := fileOut.Sync(); err != nil {
			_ = fileOut.Close()
			_ = os.Remove(req.SavePath)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("刷盘失败：%v", err)})
			return
		}
		if err := fileOut.Close(); err != nil {
			_ = os.Remove(req.SavePath)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("关闭文件失败：%v", err)})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(exportSQLFileResult{
			Path:    req.SavePath,
			Bytes:   finalOut,
			Tables:  len(tables),
			Rows:    finalRows,
			Elapsed: time.Since(startedAt).Milliseconds(),
			Failed:  failedTables,
		})
	}
}

/* ------------------------------------------------------------------ */
/* 运行 SQL 文件（库级导入）                                           */
/* ------------------------------------------------------------------ */

type importSQLReq struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	SQL      string `json:"sql"`
	// StopOnError 默认 false：遇到错误继续执行后续语句（与 Navicat 一致，便于部分修复）
	StopOnError bool `json:"stopOnError"`
	// MergeRows 连续单行 INSERT 合并成多值 INSERT 的行数（默认 200，负数 = 关闭合并）
	MergeRows int `json:"mergeRows"`
	// TaskID 进度通道标识；带上则可通过 /transfer/progress 订阅实时进度
	TaskID string `json:"taskId"`
	// TotalBytes 脚本总字节数（前端知道文件大小时传，用于算百分比）
	TotalBytes int64 `json:"totalBytes"`
}

type importSQLError struct {
	Index     int    `json:"index"`
	Statement string `json:"statement"`
	Error     string `json:"error"`
}

type importSQLResp struct {
	Statements int             `json:"statements"`
	Executed   int             `json:"executed"`
	Failed     int             `json:"failed"`
	Batches    int             `json:"batches"`
	Rows       int             `json:"rows"`
	ElapsedMs  int64           `json:"elapsedMs"`
	Errors     []importSQLError `json:"errors"`
}

// importSQL 执行一段 SQL 脚本（Navicat 的「运行 SQL 文件」）。
// 支持两种请求体：
//  1. application/json：{"database":..,"sql":"..","stopOnError":false}（小脚本，兼容旧前端）
//  2. 原始 SQL 文本（Content-Type 任意非 JSON，如 application/sql、text/plain）：
//     database / schema / stopOnError 走 query 参数。请求体边读边切分边执行，
//     内存里只留当前一条语句，几百 MB 的转储文件也不会把引擎撑爆。
func (h *DatabaseHandler) importSQL(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req importSQLReq
	var src io.Reader
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(req.SQL) == "" {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("SQL 内容为空"))
			return
		}
		src = strings.NewReader(req.SQL)
	} else {
		q := r.URL.Query()
		req.Database = q.Get("database")
		req.Schema = q.Get("schema")
		req.StopOnError = q.Get("stopOnError") == "true" || q.Get("stopOnError") == "1"
		if v := q.Get("mergeRows"); v != "" {
			if n, cerr := strconv.Atoi(v); cerr == nil {
				req.MergeRows = n
			}
		}
		req.TaskID = q.Get("taskId")
		if v := q.Get("totalBytes"); v != "" {
			if n, cerr := strconv.ParseInt(v, 10, 64); cerr == nil {
				req.TotalBytes = n
			}
		}
		src = r.Body
	}
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errReadOnlyConn)
		return
	}
	if sc := req.Schema; sc != "" {
		cfg.Schema = sc
	}
	if req.Database != "" && cfg.Type == conn.TypePostgres && cfg.Database != req.Database {
		cp := *cfg
		cp.Database = req.Database
		cp.ID = cfg.ID + "#" + req.Database
		cfg = &cp
	}

	// 进度旁路：脚本是流式读的，总量只有前端知道（totalBytes），这里只统计已读字节
	cr := &countingReader{r: src}
	reader := newScriptReader(cr, cfg.Type)
	start := time.Now()
	resp := importSQLResp{Errors: []importSQLError{}}

	sink := newProgressSink(req.TaskID, "import", req.TotalBytes)
	finishErr := ""
	defer func() { sink.Finish(finishErr) }()
	sink.Update(func(p *TransferProgress) { p.Stage = "解析脚本" })

	// 合并行数：默认 200，负数关闭（逐条执行，便于精确定位失败语句）
	mergeRows := req.MergeRows
	if mergeRows == 0 {
		mergeRows = 200
	}
	if mergeRows < 0 {
		mergeRows = 0
	}
	batch := newInsertBatcher(cfg.Type, mergeRows, 1<<20)

	// execOne 下发一条物理语句，weight 为它覆盖的源语句条数
	execOne := func(sqlText, preview string, weight int) bool {
		resp.Batches++
		// 每条下发语句都刷新一次进度：这是真正的耗时段，粒度足够细
		syncProgress := func() {
			stmts, batches, rows, failed, read := int64(resp.Statements), int64(resp.Batches),
				int64(resp.Rows), int64(resp.Failed), cr.n
			sink.Update(func(p *TransferProgress) {
				p.Statements = stmts
				p.Batches = batches
				p.Rows = rows
				p.Failed = failed
				p.BytesRead = read
				p.Stage = "执行语句"
			})
		}
		defer syncProgress()
		if _, err := h.exec.Exec(r.Context(), cfg, sqlText, req.Database); err != nil {
			resp.Failed += weight
			if len(resp.Errors) < 50 {
				resp.Errors = append(resp.Errors, importSQLError{
					Index:     resp.Statements,
					Statement: preview,
					Error:     err.Error(),
				})
			}
			return !req.StopOnError
		}
		resp.Executed += weight
		return true
	}
	// flush 把攒起来的 INSERT 合成一条下发
	flush := func() bool {
		if batch.Rows() == 0 {
			return true
		}
		sqlText := batch.SQL()
		rows := batch.Rows()
		stmts := batch.Stmts()
		batch.Reset()
		resp.Rows += rows
		return execOne(sqlText, truncate(strings.Join(strings.Fields(sqlText), " "), 200), stmts)
	}

	for {
		stmt, rerr := reader.Next()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			resp.Failed++
			resp.Errors = append(resp.Errors, importSQLError{
				Index:     resp.Statements + 1,
				Statement: "",
				Error:     rerr.Error(),
			})
			break
		}
		resp.Statements++
		// 合并通道里可能攒很久才下发一次，这里补一条「只涨字节/语句数」的进度心跳
		if resp.Statements%500 == 0 {
			stmts, read := int64(resp.Statements), cr.n
			sink.Update(func(p *TransferProgress) {
				p.Statements = stmts
				p.BytesRead = read
			})
		}
		idx := resp.Statements
		_ = idx
		// 单行 INSERT 走合并通道：同表同列连续攒够 mergeRows 行再发
		if mergeRows > 0 {
			if head, tuples, ok := parseInsertValues(stmt, cfg.Type); ok {
				if !batch.Accept(head, tuples) {
					if !flush() {
						break
					}
					batch.Accept(head, tuples)
				}
				if batch.Full() {
					if !flush() {
						break
					}
				}
				continue
			}
		}
		if !flush() {
			break
		}
		if !execOne(stmt, truncate(strings.Join(strings.Fields(stmt), " "), 200), 1) {
			break
		}
	}
	flush()
	resp.ElapsedMs = time.Since(start).Milliseconds()
	if resp.Failed > 0 {
		finishErr = fmt.Sprintf("%d 条语句执行失败", resp.Failed)
	}
	stmtsFinal, rowsFinal, readFinal := int64(resp.Statements), int64(resp.Rows), cr.n
	sink.Update(func(p *TransferProgress) {
		p.Stage = "完成"
		p.Statements = stmtsFinal
		p.Rows = rowsFinal
		p.BytesRead = readFinal
		p.Batches = int64(resp.Batches)
		p.Failed = int64(resp.Failed)
	})
	if h.store != nil && resp.Executed > 0 {
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: "ddl",
			Detail: truncate(fmt.Sprintf("[导入 SQL] %s：%d 条语句，成功 %d，失败 %d",
				cfg.Name, resp.Statements, resp.Executed, resp.Failed), 2000),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

/* ------------------------------------------------------------------ */
/* 批量插入（导入向导）                                                */
/* ------------------------------------------------------------------ */

type insertBatchReq struct {
	Schema  string  `json:"schema"`
	Table   string  `json:"table"`
	Columns []string `json:"columns"`
	Rows    [][]any `json:"rows"`
	Chunk   int     `json:"chunk"`
}

// insertBatch 一次请求写入多行（内部按 chunk 合并为多行 INSERT），导入向导用。
func (h *DatabaseHandler) insertBatch(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	cfg = cfgWithDatabase(r, cfg)
	if cfg.ReadOnly {
		writeErr(w, http.StatusForbidden, errReadOnlyConn)
		return
	}
	var req insertBatchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Table == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("缺少 table 参数"))
		return
	}
	if len(req.Columns) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("缺少列定义"))
		return
	}
	if sc := req.Schema; sc != "" {
		cfg.Schema = sc
	}
	start := time.Now()
	// 进度旁路：前端用 taskId 订阅 SSE 快照，按 chunk 落地节奏上报写入行数
	sink := newProgressSink(r.URL.Query().Get("taskId"), "import-data", 0)
	if sink != nil {
		sink.Update(func(p *TransferProgress) {
			p.Table = req.Table
			p.TotalRows = int64(len(req.Rows))
			p.Stage = "写入表数据"
		})
	}
	var finishErr string
	defer func() { sink.Finish(finishErr) }()
	var (
		n    int64
		errs []string
	)
	n, errs = h.exec.InsertRowsBatchProgress(r.Context(), cfg, req.Schema, req.Table, req.Columns, req.Rows, req.Chunk,
		func(done, total int) {
			if sink == nil {
				return
			}
			sink.Update(func(p *TransferProgress) {
				p.Rows = int64(done)
				p.TotalRows = int64(total)
				p.Failed = int64(len(errs))
				p.Stage = "写入表数据"
			})
		})
	if sink != nil {
		sink.Update(func(p *TransferProgress) {
			p.Rows = int64(len(req.Rows))
			p.Failed = int64(len(errs))
			p.Stage = "完成"
		})
	}
	if len(errs) > 0 {
		finishErr = fmt.Sprintf("%d 批写入失败", len(errs))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"inserted":  n,
		"failed":    len(req.Rows) - int(n),
		"errors":    errs,
		"elapsedMs": time.Since(start).Milliseconds(),
	})
}

/* ------------------------------------------------------------------ */
/* 小工具                                                             */
/* ------------------------------------------------------------------ */

var errReadOnlyConn = fmt.Errorf("该连接为只读模式，禁止执行写操作（可在连接编辑页关闭只读）")

// defaultSchemaFor MySQL / ClickHouse / 达梦 直接用库名当模式，PG 走 public。
func defaultSchemaFor(typ conn.ConnType, database string) string {
	switch typ {
	case conn.TypePostgres:
		return "public"
	case conn.TypeDM:
		return ""
	default:
		return database
	}
}

// schemaOrDB 把 (模式, 库) 归一成方言真正需要的 schema 参数。
func schemaOrDB(typ conn.ConnType, schema, database string) string {
	if schema != "" {
		return schema
	}
	if typ == conn.TypePostgres {
		return "public"
	}
	return database
}

func qualifyTable(d dialect.Dialect, schema, table string) string {
	if schema != "" {
		return d.EscapeIdent(schema) + "." + d.EscapeIdent(table)
	}
	return d.EscapeIdent(table)
}

// dmHasIdentity 判断导出列里是否含自增列：达梦要写原 ID 必须先 SET IDENTITY_INSERT ON。
func dmHasIdentity(ctx context.Context, h *DatabaseHandler, cfg *conn.ConnConfig,
	schema, table string, cols []string) bool {
	meta, err := h.exec.Columns(ctx, cfg, schema, table)
	if err != nil {
		return false
	}
	want := make(map[string]bool, len(cols))
	for _, c := range cols {
		want[strings.ToUpper(c)] = true
	}
	for _, m := range meta {
		if m.AutoIncrement && want[strings.ToUpper(m.Name)] {
			return true
		}
	}
	return false
}

// unqualifyDDL 去掉 MySQL / ClickHouse / 达梦 建表语句里的库（模式）名前缀，
// 让转储文件可以导入到别的库或模式。PostgreSQL 保持限定名（多模式共存，去掉会落到 search_path 首位）。
func unqualifyDDL(ddl string, d dialect.Dialect, schema, table string, typ conn.ConnType) string {
	if typ != conn.TypeMySQL && typ != conn.TypeClickHouse && typ != conn.TypeDM {
		return ddl
	}
	bare := d.EscapeIdent(table)
	pairs := [][2]string{
		// 外键 REFERENCES 里还会引用同模式的其他表，所以按「模式前缀」整体去掉
		{d.EscapeIdent(schema) + ".", ""},
		{schema + "." + bare, bare},
		{schema + ".", ""},
	}
	for _, p := range pairs {
		if p[0] != p[1] && strings.Contains(ddl, p[0]) {
			ddl = strings.ReplaceAll(ddl, p[0], p[1])
		}
	}
	return ddl
}

func sanitizeFileName(s string) string {	r := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", " ", "_")
	return r.Replace(s)
}

/* ------------------------------------------------------------------ */
/* SQL 脚本切分（跳过字符串 / 引号标识符 / 注释 / PG 的 $tag$）         */
/* ------------------------------------------------------------------ */

// splitSQLStatements 把整段脚本切成语句：复用流式切分的核心（scanSQLChunk），
// 末尾剩下的片段当作最后一条执行。
func splitSQLStatements(text string, typ conn.ConnType) []string {
	stmts, rest, _ := scanSQLChunk(text, typ)
	if rem := strings.TrimSpace(rest); rem != "" && !isOnlyComments(rem) {
		stmts = append(stmts, rem)
	}
	return stmts
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || (b >= '0' && b <= '9') ||
		(b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// scanDollarTag 识别 PG 的 $tag$ 起始标记，返回标记本身与长度。
func scanDollarTag(s string, start int) (string, int) {
	j := start + 1
	for j < len(s) {
		c := s[j]
		if c == '$' {
			return s[start : j+1], j + 1 - start
		}
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return "", 0
		}
		j++
	}
	return "", 0
}

func isOnlyComments(s string) bool {
	trimmed := strings.TrimSpace(s)
	for trimmed != "" {
		switch {
		case strings.HasPrefix(trimmed, "--"):
			nl := strings.IndexByte(trimmed, '\n')
			if nl < 0 {
				return true
			}
			trimmed = strings.TrimSpace(trimmed[nl+1:])
		case strings.HasPrefix(trimmed, "#"):
			nl := strings.IndexByte(trimmed, '\n')
			if nl < 0 {
				return true
			}
			trimmed = strings.TrimSpace(trimmed[nl+1:])
		case strings.HasPrefix(trimmed, "/*"):
			end := strings.Index(trimmed, "*/")
			if end < 0 {
				return true
			}
			trimmed = strings.TrimSpace(trimmed[end+2:])
		default:
			return false
		}
	}
	return true
}
