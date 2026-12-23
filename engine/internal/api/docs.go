package api

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/schemadoc"
	"omni-console/engine/internal/store"
)

// schemaDoc 导出数据库设计文档。
//
//	GET /api/database/{id}/schema-doc?format=md|html|docx&schema=
//
// schema 为空表示整个库：PG / 达梦按模式分章节，MySQL / ClickHouse 视为单模式（库即模式）。
func (h *DatabaseHandler) schemaDoc(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "md"
	}
	if format != "md" && format != "html" && format != "docx" {
		writeErr(w, http.StatusBadRequest, errors.New("format 仅支持 md / html / docx"))
		return
	}

	start := time.Now()
	doc := &schemadoc.Doc{
		ConnName:  cfg.Name,
		DBType:    string(cfg.Type),
		Database:  reqDBName(r, cfg),
		ConnHost:  fmt.Sprintf("%s:%d", cfg.Host, cfg.Port),
		Generated: time.Now(),
	}
	titleSchema := r.URL.Query().Get("schema")
	if doc.Database == "" {
		// MySQL / 未设默认库时，模式名就是库名，避免文档里出现空库名
		doc.Database = titleSchema
	}
	if doc.Database == "" {
		doc.Database = "(默认库)"
	}
	if titleSchema != "" {
		if titleSchema != doc.Database {
			doc.Title = fmt.Sprintf("%s 数据库设计文档（%s）", doc.Database, titleSchema)
		} else {
			// 没传 database、只传了 schema（如达梦单库）时别把同一个名字写两遍
			doc.Title = fmt.Sprintf("%s 数据库设计文档", titleSchema)
		}
	} else {
		doc.Title = fmt.Sprintf("%s 数据库设计文档", doc.Database)
	}

	// 1) 确定要导出的模式
	var schemas []string
	if s := strings.TrimSpace(titleSchema); s != "" {
		schemas = []string{s}
	} else if cfg.Type == conn.TypeMySQL || cfg.Type == conn.TypeClickHouse {
		// MySQL / ClickHouse 没有独立模式层，库名就是模式名。这里必须把请求里的 database 传下去：
		// 连接的默认库可能为空（只填了 host/user），传空串会查出 0 张表。
		schemas = []string{reqDBName(r, cfg)}
	} else {
		list, err := h.exec.Schemas(r.Context(), cfg)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		schemas = list
		if len(schemas) == 0 {
			schemas = []string{""}
		}
	}

	// 2) 逐模式取表 → 逐表并发取字段/索引/外键（保持表的原始顺序）
	for _, schema := range schemas {
		// Tables 的第三个参数是「库」而不是模式：PG 传模式名会被当成库名去连（FATAL: database 不存在），
		// 所以 PG 传空取全库非系统模式下的表，再按 t.Schema 过滤。
		tableArg := schema
		if cfg.Type == conn.TypePostgres {
			tableArg = ""
		}
		tables, err := h.exec.Tables(r.Context(), cfg, tableArg)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		base := make([]dialect.TableMeta, 0, len(tables))
		for _, t := range tables {
			if t.Type != "" && t.Type != "table" && t.Type != "base table" {
				continue
			}
			if cfg.Type == conn.TypePostgres && schema != "" && t.Schema != schema {
				continue
			}
			base = append(base, t)
		}
		sort.SliceStable(base, func(i, j int) bool { return base[i].Name < base[j].Name })

		const maxTables = 500
		if len(base) > maxTables {
			base = base[:maxTables]
		}

		docTables := make([]schemadoc.Table, len(base))
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for i, t := range base {
			wg.Add(1)
			go func(i int, t dialect.TableMeta) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				dt := schemadoc.Table{
					Schema:  schema,
					Name:    t.Name,
					Comment: t.Comment,
					Engine:  t.Engine,
					Charset: t.Charset,
					Rows:    t.Rows,
				}
				if cols, cerr := h.exec.Columns(r.Context(), cfg, schema, t.Name); cerr == nil {
					for _, c := range cols {
						dt.Columns = append(dt.Columns, schemadoc.Column{
							Name: c.Name, DataType: c.DataType, Nullable: c.Nullable, Default: c.Default,
							PrimaryKey: c.PrimaryKey, AutoIncrement: c.AutoIncrement, Comment: c.Comment,
						})
					}
				}
				if idx, ierr := h.exec.Indexes(r.Context(), cfg, schema, t.Name); ierr == nil {
					for _, ix := range idx {
						dt.Indexes = append(dt.Indexes, schemadoc.Index{
							Name: ix.Name, Columns: ix.Columns, Unique: ix.Unique, Primary: ix.Primary,
							Method: ix.Method, Where: ix.Where, Comment: ix.Comment,
						})
					}
				}
				if fks, ferr := h.exec.ForeignKeys(r.Context(), cfg, schema, t.Name); ferr == nil {
					for _, fk := range fks {
						dt.Foreigns = append(dt.Foreigns, schemadoc.ForeignKey{
							Name: fk.Name, Column: fk.Column, RefTable: fk.RefTable, RefColumn: fk.RefColumn,
							OnDelete: fk.OnDelete, OnUpdate: fk.OnUpdate,
						})
					}
				}
				docTables[i] = dt
			}(i, t)
		}
		wg.Wait()
		doc.Schemas = append(doc.Schemas, schemadoc.Schema{Name: schema, Tables: docTables})
	}

	// 3) 渲染
	var (
		payload   []byte
		mime      string
		ext       string
		renderErr error
	)
	switch format {
	case "html":
		payload, mime, ext = schemadoc.RenderHTML(doc), "text/html; charset=utf-8", "html"
	case "docx":
		payload, renderErr = schemadoc.RenderDOCX(doc)
		mime, ext = "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "docx"
	default:
		payload, mime, ext = schemadoc.RenderMarkdown(doc), "text/markdown; charset=utf-8", "md"
	}
	if renderErr != nil {
		writeErr(w, http.StatusInternalServerError, renderErr)
		return
	}

	if h.store != nil {
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: "export_doc",
			Detail: truncate(fmt.Sprintf("%s %s schema=%s format=%s tables=%d",
				cfg.Name, doc.Database, titleSchema, format, doc.TableCount()), 500),
		})
	}

	filename := docFileName(cfg.Name, doc.Database, titleSchema, ext)
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+urlEscape(filename))
	w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
	w.Header().Set("X-Export-Tables", fmt.Sprint(doc.TableCount()))
	w.Header().Set("X-Export-Elapsed-Ms", fmt.Sprint(time.Since(start).Milliseconds()))
	_, _ = w.Write(payload)
}

// docFileName 生成下载文件名：连接_库[_模式]_yyyyMMdd-HHmmss.扩展名，非法字符替换下划线。
func docFileName(connName, database, schema, ext string) string {
	parts := []string{connName, database}
	if schema != "" {
		parts = append(parts, schema)
	}
	parts = append(parts, time.Now().Format("20060102-150405"))
	name := strings.Join(parts, "_") + "." + ext
	repl := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", " ", "")
	return repl.Replace(name)
}

// urlEscape 按 RFC 5987 转义文件名（仅需处理非 ASCII 与保留字符）。
func urlEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}
