package api

// 表数据导出（多表 / 单表，引擎侧流式生成）。
//
// 为什么放在引擎侧：以前是前端 void pageTable() 把每张表整表读进 JS 内存，
// 再拼成一个 Blob 下载。`每表行数` 设到 100 万 × 多张表时，浏览器光存数据就要几个 GB，
// WebView 直接卡死。这里改成「游标逐行读 → 直接写成文件字节」：
//
//   - 内存占用与表大小无关（只有 bufio 的 64KB 和当前行）；
//   - savePath 模式下连 HTTP 回传都没有，桌面端 GB 级导出不进 WebView；
//   - 浏览器不传 savePath，边生成边流回响应，配合 File System Access 边收边落盘。
//
// 输出契约与前端 buildMultiExport 保持一致（同一个文件、同样的 sheet / 清单 / 层级），
// 这样同一份数据无论从哪条路径导出，下游导入都能认：
//   - csv  多表 → zip（每表一个 .csv + metadata.json 清单，参考 Nacos 导出）
//   - xlsx       → 一个工作簿，每表一个 sheet，多表时补 _meta 映射 sheet
//   - json  / xml / html → 单文件，多表聚合成一个对象 / 一棵树 / 一页
//   - sql        → 单文件，每条记录一条 INSERT（Navicat 风格）

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/sqlexec"
)

// csvBundleManifest 是 CSV 包里的清单文件名，描述「包内文件 ↔ 库表」的映射。
const csvBundleManifest = "metadata.json"

// xlsxMetaSheet 是 Excel 里描述「sheet ↔ 库表」映射的工作表名（保留名）。
const xlsxMetaSheet = "_meta"

type exportDataReq struct {
	// Database 目标库；留空用连接默认库
	Database string `json:"database"`
	// Schema 表所在模式；留空按方言取默认
	Schema string `json:"schema"`
	// Tables 要导出的表（必填，按顺序输出）
	Tables []string `json:"tables"`
	// Format csv / xlsx / json / xml / html / sql
	Format string `json:"format"`
	// MaxRows 每张表最多导出行数，0 = 不限
	MaxRows int `json:"maxRows"`
	// TaskID 进度通道标识；带上则可通过 /transfer/progress 订阅实时进度
	TaskID string `json:"taskId"`
	// SavePath 直接落盘路径（桌面端原生保存）：非空时引擎把文件写进该路径，
	// 响应体改成一段 JSON 统计，不再把内容经 HTTP 回传。
	SavePath string `json:"savePath"`
}

// exportDataFileResult 是 savePath 模式下的响应体（流式模式不返回 JSON）。
type exportDataFileResult struct {
	Path    string   `json:"path"`
	Bytes   int64    `json:"bytes"`
	Tables  int      `json:"tables"`
	Rows    int64    `json:"rows"`
	Elapsed int64    `json:"elapsedMs"`
	Failed  []string `json:"failed"`
}

// dataTable 是一张待导出的表及其在输出文件里的位置标识。
type dataTable struct {
	name   string
	schema string
	cols   []dataCol
	// file zip 包内的文件名（csv）
	file string
	// sheet xlsx 工作表名
	sheet string
	// key json / xml 里的键（跨 schema 同名时加前缀）
	key string
	rows int64
}

type dataCol struct {
	name string
	typ  string
}

/* ------------------------------------------------------------------ */
/* 入口                                                                */
/* ------------------------------------------------------------------ */

func (h *DatabaseHandler) exportData(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.conns.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var req exportDataReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	format := strings.ToLower(strings.TrimSpace(req.Format))
	switch format {
	case "csv", "xlsx", "json", "xml", "html", "sql":
	default:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("不支持的导出格式：%s", req.Format))
		return
	}
	if len(req.Tables) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("请选择要导出的表"))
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
	// 库级导出：PostgreSQL 必须连到目标库，其余方言由 session 的 USE 处理
	if dbName != "" && cfg.Type == conn.TypePostgres && cfg.Database != dbName {
		cp := *cfg
		cp.Database = dbName
		cp.ID = cfg.ID + "#" + dbName
		cfg = &cp
	}

	// 列信息一次取齐（表头、空表也要写表头）；取不到就退化成「按行给什么写什么」
	tables := make([]*dataTable, 0, len(req.Tables))
	seenFile := map[string]bool{csvBundleManifest: true}
	seenSheet := map[string]bool{xlsxMetaSheet: true}
	nameCount := map[string]int{}
	for _, t := range req.Tables {
		nameCount[t]++
	}
	for _, name := range req.Tables {
		t := &dataTable{name: name, schema: schema}
		if meta, err := h.exec.Columns(r.Context(), cfg, schema, name); err == nil {
			for _, c := range meta {
				t.cols = append(t.cols, dataCol{name: c.Name, typ: c.DataType})
			}
		}
		// zip 条目名：重名追加 _2、_3；清单名保留
		base := sanitizeFileName(name)
		file := base + ".csv"
		for n := 2; seenFile[file]; n++ {
			file = base + "_" + strconv.Itoa(n) + ".csv"
		}
		seenFile[file] = true
		t.file = file
		// sheet 名：31 字符上限、去掉非法字符；_meta 保留
		sheet := sheetNameFor(name)
		for n := 2; seenSheet[sheet]; n++ {
			sheet = sheetNameFor(name + "_" + strconv.Itoa(n))
		}
		seenSheet[sheet] = true
		t.sheet = sheet
		// json / xml 的键：同名表各自带上 schema 前缀
		if nameCount[name] > 1 && schema != "" {
			t.key = schema + "." + name
		} else {
			t.key = name
		}
		tables = append(tables, t)
	}

	base := sanitizeFileName(firstNonEmpty(dbName, schema, "export"))
	stamp := time.Now().Format("20060102_150405")
	single := len(tables) == 1
	var fileName, contentType string
	switch format {
	case "csv":
		if single {
			fileName = "table_" + sanitizeFileName(tables[0].name) + ".csv"
			contentType = "text/csv; charset=utf-8"
		} else {
			fileName = base + "_csv_" + stamp + ".zip"
			contentType = "application/zip"
		}
	case "xlsx":
		fileName = base + "_" + stamp + ".xlsx"
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case "json":
		fileName, contentType = pickName(single, tables, base, stamp, "json"), "application/json; charset=utf-8"
	case "xml":
		fileName, contentType = pickName(single, tables, base, stamp, "xml"), "application/xml; charset=utf-8"
	case "html":
		fileName, contentType = pickName(single, tables, base, stamp, "html"), "text/html; charset=utf-8"
	case "sql":
		fileName, contentType = pickName(single, tables, base, stamp, "sql"), "text/plain; charset=utf-8"
	}

	// 两种输出方式：流式回 HTTP（浏览器边收边落盘）/ savePath 引擎直写（桌面端）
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
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))
		w.Header().Set("X-Export-Tables", strconv.Itoa(len(tables)))
		w.WriteHeader(http.StatusOK)
	}
	startedAt := time.Now()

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

	// 估算总行数（只读系统表，很快）：没有它单表千万行会长期停在 0%
	var est int64
	for _, t := range tables {
		est += estimateTableRows(r.Context(), h, cfg, schema, t.name)
	}
	if req.MaxRows > 0 {
		if capRows := int64(req.MaxRows) * int64(len(tables)); est > capRows {
			est = capRows
		}
	}
	sink.Update(func(p *TransferProgress) { p.TotalRows = est })

	c := &dataExportCtx{
		ctx:    r.Context(),
		h:      h,
		cfg:    cfg,
		d:      d,
		dbName: dbName,
		schema: schema,
		req:    &req,
		tables: tables,
		bw:     bw,
		cw:     cw,
		sink:   sink,
		base:   base,
		stamp:  stamp,
	}

	switch format {
	case "csv":
		c.writeCSV(single)
	case "xlsx":
		c.writeXLSX()
	case "json":
		c.writeJSON()
	case "xml":
		c.writeXML()
	case "html":
		c.writeHTML()
	case "sql":
		c.writeSQL()
	}

	if err := bw.Flush(); err != nil && fileOut == nil {
		// 客户端断开（浏览器取消下载）不算错误，直接收尾
		_ = err
	}
	finalRows, finalOut := c.totalRows, cw.n
	sink.Update(func(p *TransferProgress) {
		p.Stage = "完成"
		p.Rows = finalRows
		p.BytesOut = finalOut
		p.TableIndex = len(tables)
		p.Failed = int64(len(c.failed))
	})
	if len(c.failed) > 0 {
		finishErr = fmt.Sprintf("%d 张表导出失败：%s", len(c.failed), strings.Join(c.failed, "、"))
	}

	if fileOut != nil {
		if err := fileOut.Sync(); err != nil {
			_ = fileOut.Close()
			_ = os.Remove(req.SavePath)
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("刷盘失败：%w", err))
			return
		}
		if err := fileOut.Close(); err != nil {
			_ = os.Remove(req.SavePath)
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("关闭文件失败：%w", err))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		failedOut := c.failed
		if failedOut == nil {
			failedOut = []string{}
		}
		_ = json.NewEncoder(w).Encode(exportDataFileResult{
			Path:    req.SavePath,
			Bytes:   finalOut,
			Tables:  len(tables),
			Rows:    finalRows,
			Elapsed: time.Since(startedAt).Milliseconds(),
			Failed:  failedOut,
		})
	}
}

func pickName(single bool, tables []*dataTable, base, stamp, ext string) string {
	if single {
		return "table_" + sanitizeFileName(tables[0].name) + "." + ext
	}
	return base + "_" + stamp + "." + ext
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

/* ------------------------------------------------------------------ */
/* 流式上下文                                                          */
/* ------------------------------------------------------------------ */

type dataExportCtx struct {
	ctx    context.Context
	h      *DatabaseHandler
	cfg    *conn.ConnConfig
	d      dialect.Dialect
	dbName string
	schema string
	req    *exportDataReq

	tables []*dataTable
	bw     *bufio.Writer
	cw     *countingWriter
	sink   *progressSink

	base  string
	stamp string

	totalRows int64
	failed    []string
}

// streamTable 用游标逐行读一张表，回调里直接写进输出文件。
// 内存只占当前行，与表大小无关。
func (c *dataExportCtx) streamTable(t *dataTable, idx int, stage string, fn func(row []any) error) error {
	c.sink.Update(func(p *TransferProgress) {
		p.Table = t.name
		p.TableIndex = idx + 1
		p.Stage = stage
	})
	q := "SELECT * FROM " + qualifyTable(c.d, c.schema, t.name)
	if c.req.MaxRows > 0 {
		q = c.d.Paginate(q, 0, c.req.MaxRows)
	}
	var flushed int
	n, err := c.h.exec.QueryStream(c.ctx, c.cfg, q, c.req.MaxRows,
		func(cols []sqlexec.Column, row []any) error {
			if err := fn(row); err != nil {
				return err
			}
			t.rows++
			// 每 200 行刷一次进度：数字在跳，又不至于每行抢锁
			if t.rows%200 == 0 {
				rowsNow, outNow := c.totalRows+t.rows, c.cw.n
				c.sink.Update(func(p *TransferProgress) {
					p.Rows = rowsNow
					p.BytesOut = outNow
				})
			}
			// 每 2000 行冲一次缓冲：及时发现客户端断开，也不至于每行一次系统调用
			flushed++
			if flushed >= 2000 {
				flushed = 0
				return c.bw.Flush()
			}
			return nil
		}, c.dbName)
	if err != nil {
		return err
	}
	_ = n
	c.totalRows += t.rows
	rowsFinal, outFinal := c.totalRows, c.cw.n
	c.sink.Update(func(p *TransferProgress) {
		p.Rows = rowsFinal
		p.BytesOut = outFinal
	})
	return nil
}

// colsOf 返回列名；列信息取不到时退回 streamed 首行给出的列。
func (t *dataTable) colsOf(streamed []sqlexec.Column) []string {
	if len(t.cols) > 0 {
		out := make([]string, len(t.cols))
		for i, c := range t.cols {
			out[i] = c.name
		}
		return out
	}
	out := make([]string, len(streamed))
	for i, c := range streamed {
		out[i] = c.Name
	}
	return out
}

/* ------------------------------------------------------------------ */
/* CSV（单表直出 / 多表打 zip + metadata.json）                        */
/* ------------------------------------------------------------------ */

func (c *dataExportCtx) writeCSV(single bool) {
	if single {
		c.bw.WriteString("\ufeff")
		c.csvTable(c.tables[0], 0)
		return
	}

	zw := zip.NewWriter(c.bw)
	for i, t := range c.tables {
		w, err := zw.Create(t.file)
		if err != nil {
			c.failed = append(c.failed, t.name+"（打包）")
			continue
		}
		fw := bufio.NewWriterSize(w, 64*1024)
		// 与单表 csv 一致：UTF-8 BOM，Excel 打开中文不乱码
		fw.WriteString("\ufeff")
		if err := c.csvRows(t, i, fw); err != nil {
			c.failed = append(c.failed, t.name+"（数据）")
		}
		_ = fw.Flush()
	}
	// 清单最后写：每张表的行数要导完才知道
	mw, err := zw.Create(csvBundleManifest)
	if err == nil {
		_ = json.NewEncoder(mw).Encode(c.csvManifest())
	}
	if err := zw.Close(); err != nil {
		c.failed = append(c.failed, "zip 收尾")
	}
}

func (c *dataExportCtx) csvTable(t *dataTable, idx int) {
	if err := c.csvRows(t, idx, c.bw); err != nil {
		c.failed = append(c.failed, t.name+"（数据）")
	}
}

func (c *dataExportCtx) csvRows(t *dataTable, idx int, w io.Writer) error {
	headerDone := false
	if len(t.cols) > 0 {
		names := make([]string, len(t.cols))
		for i, col := range t.cols {
			names[i] = csvField(col.name, false)
		}
		fmt.Fprint(w, strings.Join(names, ","), "\r\n")
		headerDone = true
	}
	return c.streamTable(t, idx, "导出表数据", func(row []any) error {
		if !headerDone {
			names := make([]string, len(row))
			for i := range row {
				names[i] = csvField("col_"+strconv.Itoa(i+1), false)
			}
			fmt.Fprint(w, strings.Join(names, ","), "\r\n")
			headerDone = true
		}
		fields := make([]string, len(row))
		for i, v := range row {
			fields[i] = csvField(displayValue(v), isNullValue(v))
		}
		_, err := fmt.Fprint(w, strings.Join(fields, ","), "\r\n")
		return err
	})
}

// csvManifest 复刻前端的 metadata.json：包内文件 ↔ 库表映射。
func (c *dataExportCtx) csvManifest() map[string]any {
	files := make([]map[string]any, 0, len(c.tables))
	for _, t := range c.tables {
		files = append(files, map[string]any{
			"file":     t.file,
			"table":    t.name,
			"schema":   t.schema,
			"database": firstNonEmpty(c.dbName, ""),
			"rows":     t.rows,
			"columns":  t.colsOf(nil),
		})
	}
	return map[string]any{
		"kind":       "omni-console/csv-bundle",
		"version":    1,
		"database":   c.dbName,
		"schema":     c.schema,
		"exportedAt": time.Now().UTC().Format(time.RFC3339),
		"files":      files,
	}
}

/* ------------------------------------------------------------------ */
/* XLSX（最小 OOXML 包装器，sheet 逐个流式写）                         */
/* ------------------------------------------------------------------ */

// 说明：不引第三方库，手写这几份 XML 足够 Excel / WPS / pandas 正常打开。
// 单元格一律走 inlineStr，避免 sharedStrings 需要全量回填。
func (c *dataExportCtx) writeXLSX() {
	zw := zip.NewWriter(c.bw)
	n := len(c.tables)

	// 1) [Content_Types].xml
	if w, err := zw.Create("[Content_Types].xml"); err == nil {
		var b strings.Builder
		b.WriteString(xmlHeader)
		b.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
		b.WriteString(`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>`)
		b.WriteString(`<Default Extension="xml" ContentType="application/xml"/>`)
		b.WriteString(`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)
		b.WriteString(`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`)
		for i := 0; i <= n; i++ {
			fmt.Fprintf(&b, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i+1)
		}
		b.WriteString(`</Types>`)
		_, _ = io.WriteString(w, b.String())
	}
	// 2) _rels/.rels
	if w, err := zw.Create("_rels/.rels"); err == nil {
		_, _ = io.WriteString(w, xmlHeader+
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`+
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>`+
			`</Relationships>`)
	}
	// 3) xl/workbook.xml
	if w, err := zw.Create("xl/workbook.xml"); err == nil {
		var b strings.Builder
		b.WriteString(xmlHeader)
		b.WriteString(`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`)
		for i, t := range c.tables {
			fmt.Fprintf(&b, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xmlEsc(t.sheet), i+1, i+1)
		}
		// 多表时补一张 _meta：sheet ↔ 库表映射，导入时靠它反查目标表
		if n > 1 {
			fmt.Fprintf(&b, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xlsxMetaSheet, n+1, n+1)
		}
		b.WriteString(`</sheets></workbook>`)
		_, _ = io.WriteString(w, b.String())
	}
	// 4) xl/_rels/workbook.xml.rels
	if w, err := zw.Create("xl/_rels/workbook.xml.rels"); err == nil {
		var b strings.Builder
		b.WriteString(xmlHeader)
		b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
		total := n
		if n > 1 {
			total = n + 1
		}
		for i := 0; i < total; i++ {
			fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, i+1, i+1)
		}
		fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`, total+1)
		b.WriteString(`</Relationships>`)
		_, _ = io.WriteString(w, b.String())
	}
	// 5) xl/styles.xml（最小可用）
	if w, err := zw.Create("xl/styles.xml"); err == nil {
		_, _ = io.WriteString(w, xmlHeader+
			`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`+
			`<fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts>`+
			`<fills count="1"><fill><patternFill patternType="none"/></fill></fills>`+
			`<borders count="1"><border/></borders>`+
			`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>`+
			`<cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs>`+
			`</styleSheet>`)
	}

	// 6) 数据 sheet：逐表流式写行
	for i, t := range c.tables {
		w, err := zw.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1))
		if err != nil {
			c.failed = append(c.failed, t.name+"（写入）")
			continue
		}
		fw := bufio.NewWriterSize(w, 64*1024)
		fw.WriteString(xmlHeader)
		fw.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
		rowNo := 0
		writeRow := func(vals []string, raw []any) {
			rowNo++
			fmt.Fprintf(fw, `<row r="%d">`, rowNo)
			for ci := range vals {
				ref := colName(ci) + strconv.Itoa(rowNo)
				if raw != nil && isNullValue(raw[ci]) {
					continue // 空值不写单元格，Excel 里就是空白
				}
				if raw != nil {
					writeXLSXCell(fw, ref, raw[ci])
				} else {
					fw.WriteString(inlineStrCell(ref, vals[ci]))
				}
			}
			fw.WriteString(`</row>`)
		}
		if len(t.cols) > 0 {
			names := make([]string, len(t.cols))
			for ci, col := range t.cols {
				names[ci] = col.name
			}
			writeRow(names, nil)
		}
		err = c.streamTable(t, i, "导出表数据", func(row []any) error {
			if rowNo == 0 {
				names := make([]string, len(row))
				for ci := range row {
					names[ci] = "col_" + strconv.Itoa(ci+1)
				}
				writeRow(names, nil)
			}
			writeRow(make([]string, len(row)), row)
			return nil
		})
		if err != nil {
			c.failed = append(c.failed, t.name+"（数据）")
		}
		fw.WriteString(`</sheetData></worksheet>`)
		_ = fw.Flush()
	}

	// 7) _meta sheet
	if n > 1 {
		w, err := zw.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", n+1))
		if err == nil {
			fw := bufio.NewWriterSize(w, 64*1024)
			fw.WriteString(xmlHeader)
			fw.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
			exportedAt := time.Now().UTC().Format(time.RFC3339)
			rowNo := 0
			writeMetaRow := func(vals []string) {
				rowNo++
				fmt.Fprintf(fw, `<row r="%d">`, rowNo)
				for ci, v := range vals {
					fw.WriteString(inlineStrCell(colName(ci)+strconv.Itoa(rowNo), v))
				}
				fw.WriteString(`</row>`)
			}
			writeMetaRow([]string{"sheet", "database", "schema", "table", "rows", "exportedAt"})
			for _, t := range c.tables {
				writeMetaRow([]string{t.sheet, c.dbName, t.schema, t.name, strconv.FormatInt(t.rows, 10), exportedAt})
			}
			fw.WriteString(`</sheetData></worksheet>`)
			_ = fw.Flush()
		}
	}

	if err := zw.Close(); err != nil {
		c.failed = append(c.failed, "xlsx 收尾")
	}
}

const xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

// colName 0 → A，25 → Z，26 → AA。
func colName(i int) string {
	s := ""
	for i >= 0 {
		s = string(rune('A'+i%26)) + s
		i = i/26 - 1
	}
	return s
}

func inlineStrCell(ref, v string) string {
	return `<c r="` + ref + `" t="inlineStr"><is><t xml:space="preserve">` + xmlEsc(v) + `</t></is></c>`
}

// writeXLSXCell：数字/布尔写成原生类型（下游能直接计算），其余按文本。
func writeXLSXCell(w io.Writer, ref string, v any) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			io.WriteString(w, inlineStrCell(ref, numString(x)))
			return
		}
		fmt.Fprintf(w, `<c r="%s"><v>%s</v></c>`, ref, numString(x))
	case float32:
		fmt.Fprintf(w, `<c r="%s"><v>%s</v></c>`, ref, numString(float64(x)))
	case int64:
		fmt.Fprintf(w, `<c r="%s"><v>%d</v></c>`, ref, x)
	case int:
		fmt.Fprintf(w, `<c r="%s"><v>%d</v></c>`, ref, x)
	case bool:
		if x {
			fmt.Fprintf(w, `<c r="%s" t="b"><v>1</v></c>`, ref)
		} else {
			fmt.Fprintf(w, `<c r="%s" t="b"><v>0</v></c>`, ref)
		}
	default:
		io.WriteString(w, inlineStrCell(ref, displayValue(v)))
	}
}

/* ------------------------------------------------------------------ */
/* JSON                                                                */
/* ------------------------------------------------------------------ */

func (c *dataExportCtx) writeJSON() {
	c.bw.WriteString("\ufeff{\n")
	for i, t := range c.tables {
		if i > 0 {
			c.bw.WriteString(",\n")
		}
		fmt.Fprintf(c.bw, "  %s: [", jsonQuote(t.key))
		first := true
		err := c.streamTable(t, i, "导出表数据", func(row []any) error {
			if !first {
				c.bw.WriteString(",")
			}
			first = false
			c.bw.WriteString("\n    {")
			names := t.colsOf(nil)
			for ci, v := range row {
				if ci > 0 {
					c.bw.WriteString(",")
				}
				name := "col_" + strconv.Itoa(ci+1)
				if ci < len(names) {
					name = names[ci]
				}
				c.bw.WriteString(jsonQuote(name))
				c.bw.WriteString(":")
				c.bw.WriteString(jsonValue(v))
			}
			c.bw.WriteString("}")
			return nil
		})
		if err != nil {
			c.failed = append(c.failed, t.name+"（数据）")
		}
		if !first {
			c.bw.WriteString("\n  ")
		}
		c.bw.WriteString("]")
	}
	c.bw.WriteString("\n}\n")
}

/* ------------------------------------------------------------------ */
/* XML                                                                 */
/* ------------------------------------------------------------------ */

func (c *dataExportCtx) writeXML() {
	exportedAt := time.Now().UTC().Format(time.RFC3339)
	c.bw.WriteString("\ufeff")
	c.bw.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(c.bw, `<database name="%s" exportedAt="%s" tables="%d">`+"\n",
		xmlEsc(c.dbName), xmlEsc(exportedAt), len(c.tables))
	for i, t := range c.tables {
		fmt.Fprintf(c.bw, `  <table name="%s" key="%s" schema="%s">`+"\n", xmlEsc(t.name), xmlEsc(t.key), xmlEsc(t.schema))
		names := t.colsOf(nil)
		err := c.streamTable(t, i, "导出表数据", func(row []any) error {
			c.bw.WriteString("    <row>\n")
			for ci, v := range row {
				name := "col_" + strconv.Itoa(ci+1)
				if ci < len(names) {
					name = names[ci]
				}
				if isNullValue(v) {
					fmt.Fprintf(c.bw, "      <col name=\"%s\" null=\"true\"/>\n", xmlEsc(name))
					continue
				}
				fmt.Fprintf(c.bw, "      <col name=\"%s\">%s</col>\n", xmlEsc(name), xmlEsc(displayValue(v)))
			}
			c.bw.WriteString("    </row>\n")
			return nil
		})
		if err != nil {
			c.failed = append(c.failed, t.name+"（数据）")
		}
		// 行数只有导完才知道，所以放在 table 尾部而不是属性上（XML 属性必须在前）
		fmt.Fprintf(c.bw, `    <summary rows="%d" columns="%d"/>`+"\n  </table>\n", t.rows, len(names))
	}
	c.bw.WriteString("</database>\n")
}

/* ------------------------------------------------------------------ */
/* HTML                                                                */
/* ------------------------------------------------------------------ */

const exportPageStyle = `  body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;padding:24px;color:#1e293b}
  h1{font-size:20px;margin:0 0 6px}
  h2{font-size:15px;margin:28px 0 8px;padding-bottom:4px;border-bottom:1px solid #e2e8f0}
  h2 .meta{font-size:12px;color:#64748b;font-weight:400;margin-left:6px}
  .meta{color:#64748b;font-size:12px;margin:0 0 16px}
  table{border-collapse:collapse;width:100%;font-size:13px}
  th,td{border:1px solid #e2e8f0;padding:6px 10px;text-align:left;white-space:nowrap}
  th{background:#f1f5f9;font-weight:600}
  tr:nth-child(even){background:#f8fafc}`

func (c *dataExportCtx) writeHTML() {
	title := firstNonEmpty(c.dbName, "导出结果")
	exportedAt := time.Now().Format("2006-01-02 15:04:05")
	c.bw.WriteString("\ufeff")
	c.bw.WriteString("<!DOCTYPE html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"UTF-8\">\n")
	fmt.Fprintf(c.bw, "<title>%s</title>\n<style>\n%s\n</style>\n</head>\n<body>\n", htmlEsc(title), exportPageStyle)
	fmt.Fprintf(c.bw, "<h1>%s</h1>\n", htmlEsc(title))
	fmt.Fprintf(c.bw, `<p class="meta">导出时间 %s · 共 %d 张表</p>`+"\n", htmlEsc(exportedAt), len(c.tables))

	for i, t := range c.tables {
		names := t.colsOf(nil)
		meta := fmt.Sprintf("（%d 列", len(names))
		if t.schema != "" {
			meta += " · " + htmlEsc(t.schema)
		}
		meta += "）"
		// 行数要边写边数，标题先在流里占住，行数用 <span> 由脚本补？不用：标题只写列数，
		// 完整行数写在表尾的 <p class="meta">，避免为了计数把整表缓存进内存。
		fmt.Fprintf(c.bw, "<h2>%s<span class=\"meta\">%s</span></h2>\n", htmlEsc(t.name), meta)
		c.bw.WriteString("<table>\n<thead><tr>")
		for _, n := range names {
			fmt.Fprintf(c.bw, "<th>%s</th>", htmlEsc(n))
		}
		c.bw.WriteString("</tr></thead>\n<tbody>\n")
		err := c.streamTable(t, i, "导出表数据", func(row []any) error {
			c.bw.WriteString("<tr>")
			for _, v := range row {
				fmt.Fprintf(c.bw, "<td>%s</td>", htmlEsc(displayValue(v)))
			}
			c.bw.WriteString("</tr>\n")
			return nil
		})
		if err != nil {
			c.failed = append(c.failed, t.name+"（数据）")
		}
		c.bw.WriteString("</tbody>\n</table>\n")
		fmt.Fprintf(c.bw, `<p class="meta">%s：%d 行</p>`+"\n", htmlEsc(t.name), t.rows)
	}
	c.bw.WriteString("</body>\n</html>\n")
}

/* ------------------------------------------------------------------ */
/* SQL（数据导入脚本，一条记录一条 INSERT）                            */
/* ------------------------------------------------------------------ */

func (c *dataExportCtx) writeSQL() {
	exportedAt := time.Now().Format("2006-01-02 15:04:05")
	c.bw.WriteString("\ufeff")
	c.bw.WriteString("-- omni-console data export\n")
	fmt.Fprintf(c.bw, "-- database: %s\n-- tables: %d\n-- exportedAt: %s\n\n", c.dbName, len(c.tables), exportedAt)
	for i, t := range c.tables {
		ref := qualifyTable(c.d, t.schema, t.name)
		// 与转储一致：MySQL / ClickHouse / 达梦 不带库名，跨库导入才不会写到源库
		switch c.cfg.Type {
		case conn.TypeMySQL, conn.TypeClickHouse, conn.TypeDM:
			ref = c.d.EscapeIdent(t.name)
		}
		var colList string
		err := c.streamTable(t, i, "导出表数据", func(row []any) error {
			if colList == "" {
				names := t.colsOf(nil)
				quoted := make([]string, len(row))
				for ci := range row {
					name := "col_" + strconv.Itoa(ci+1)
					if ci < len(names) {
						name = names[ci]
					}
					quoted[ci] = c.d.EscapeIdent(name)
				}
				colList = strings.Join(quoted, ", ")
				fmt.Fprintf(c.bw, "-- Records of %s\n", t.name)
			}
			vals := make([]string, len(row))
			for ci, v := range row {
				vals[ci] = sqlexec.LiteralFor(c.cfg.Type, v)
			}
			_, err := fmt.Fprintf(c.bw, "INSERT INTO %s (%s) VALUES (%s);\n", ref, colList, strings.Join(vals, ", "))
			return err
		})
		if err != nil {
			c.failed = append(c.failed, t.name+"（数据）")
		}
		fmt.Fprintf(c.bw, "-- %d rows exported\n\n", t.rows)
	}
	fmt.Fprintf(c.bw, "-- omni:export tables=%d rows=%d\n", len(c.tables), c.totalRows)
}

/* ------------------------------------------------------------------ */
/* 值 → 文本                                                           */
/* ------------------------------------------------------------------ */

func isNullValue(v any) bool {
	return v == nil
}

// displayValue 对齐前端 formatDisplay：null → "NULL"，对象 → JSON，其余 String()。
func displayValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		return x
	case []byte:
		if utf8.Valid(x) {
			return string(x)
		}
		return string(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return numString(x)
	case float32:
		return numString(float64(x))
	case int64:
		return strconv.FormatInt(x, 10)
	case time.Time:
		return x.Format(time.RFC3339)
	default:
		if b, err := json.Marshal(v); err == nil && strings.HasPrefix(string(b), "{") {
			return string(b)
		}
		return fmt.Sprint(v)
	}
}

// numString 尽量按 JS 的 Number#toString 输出（整数不带 .0，不用科学计数法）。
func numString(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// csvField 与前端 csvField 一致：NULL 原样写、歧义值加引号。
func csvField(s string, isNull bool) string {
	if isNull {
		return "NULL"
	}
	ambiguous := s == "" || strings.EqualFold(s, "null") ||
		(strings.TrimLeftFunc(s, unicode.IsSpace) != s) ||
		(strings.TrimRightFunc(s, unicode.IsSpace) != s)
	if ambiguous || strings.ContainsAny(s, "\",\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// xmlEsc 转义 XML 文本/属性，并剔除 XML 1.0 不允许的控制字符。
func xmlEsc(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		case '\t', '\n', '\r':
			b.WriteRune(r)
		default:
			if r < 0x20 {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func htmlEsc(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// jsonQuote 用标准库做字符串转义，保持一致且不用自己处理代理对。
func jsonQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

// jsonValue 把数据库值写成 JSON 字面量：数字/布尔保原生类型，其余按文本。
func jsonValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return jsonQuote(numString(x))
		}
		return numString(x)
	case float32:
		return numString(float64(x))
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case json.RawMessage:
		return string(x)
	default:
		return jsonQuote(displayValue(v))
	}
}

// sheetNameFor 复刻前端规则：去掉 Excel 不允许的字符，截到 31 字符。
func sheetNameFor(table string) string {
	if table == "" {
		return "Sheet1"
	}
	var b strings.Builder
	for _, r := range table {
		switch r {
		case '\\', '/', '?', '*', '[', ']', ':':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := b.String()
	if utf8.RuneCountInString(s) > 31 {
		out := []rune(s)
		s = string(out[:31])
	}
	s = strings.TrimPrefix(s, "'")
	s = strings.TrimSuffix(s, "'")
	if s == "" {
		s = "Sheet1"
	}
	return s
}
