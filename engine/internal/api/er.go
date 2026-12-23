package api

import (
	"net/http"
	"sort"
	"sync"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// ERColumn ER 图里的一个字段。
type ERColumn struct {
	Name     string `json:"name"`
	DataType string `json:"dataType"`
	PK       bool   `json:"pk"`
	Nullable bool   `json:"nullable"`
	Comment  string `json:"comment,omitempty"`
}

// ERTable ER 图里的一个表。
type ERTable struct {
	Schema  string     `json:"schema"`
	Name    string     `json:"name"`
	Rows    int64      `json:"rows"`
	Columns []ERColumn `json:"columns"`
	// 无法读取字段时的降级标记（表格仍画出，只是没有字段）
	Empty bool `json:"empty,omitempty"`
}

// ERRelation 外键关系（一张图里所有的边）。
type ERRelation struct {
	Name       string `json:"name"`
	FromTable  string `json:"fromTable"`
	FromColumn string `json:"fromColumn"`
	ToTable    string `json:"toTable"`
	ToColumn   string `json:"toColumn"`
}

// erDiagram 一次返回整张 ER 图所需的数据：表 + 字段 + 外键。
// 后端按方言复用已实现的 Tables/Columns/ForeignKeys（列注释、主键、聚合类型都已适配），
// 表多时并发取，避免前端逐表 N×2 次请求。
func (h *DatabaseHandler) erDiagram(w http.ResponseWriter, r *http.Request) {
	cfg, ok := h.resolveConn(w, r)
	if !ok {
		return
	}
	schema := r.URL.Query().Get("schema")
	tables, err := h.exec.Tables(r.Context(), cfg, schema)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// 只画基表：视图没有外键，字段也常常是计算列
	base := make([]dialect.TableMeta, 0, len(tables))
	for _, t := range tables {
		if t.Type == "" || t.Type == "table" || t.Type == "base table" {
			base = append(base, t)
		}
	}
	// 表太多会让图不可读，前端会分页/筛选，这里先按行数降序保留前 200 张
	sort.SliceStable(base, func(i, j int) bool { return base[i].Rows > base[j].Rows })
	const maxTables = 200
	if len(base) > maxTables {
		base = base[:maxTables]
	}

	out := make([]ERTable, len(base))
	relations := make([]ERRelation, 0, 64)
	var mu sync.Mutex
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup

	for i, t := range base {
		wg.Add(1)
		go func(i int, t dialect.TableMeta) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			et := ERTable{Schema: t.Schema, Name: t.Name, Rows: t.Rows}
			if cols, cerr := h.exec.Columns(r.Context(), cfg, t.Schema, t.Name); cerr == nil {
				for _, c := range cols {
					et.Columns = append(et.Columns, ERColumn{
						Name: c.Name, DataType: c.DataType, PK: c.PrimaryKey,
						Nullable: c.Nullable, Comment: c.Comment,
					})
				}
			} else {
				et.Empty = true
			}
			out[i] = et

			if fks, ferr := h.exec.ForeignKeys(r.Context(), cfg, t.Schema, t.Name); ferr == nil {
				mu.Lock()
				for _, fk := range fks {
					relations = append(relations, ERRelation{
						Name: fk.Name, FromTable: t.Name, FromColumn: fk.Column,
						ToTable: fk.RefTable, ToColumn: fk.RefColumn,
					})
				}
				mu.Unlock()
			}
		}(i, t)
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{
		"schema":    schema,
		"dbType":    string(cfg.Type),
		"tables":    out,
		"relations": relations,
		"truncated": len(tables) > len(base),
	})
}

// erSupported 判断连接类型是否支持 ER 图（仅关系型库）。
func erSupported(typ conn.ConnType) bool {
	return typ == conn.TypeMySQL || typ == conn.TypePostgres || typ == conn.TypeDM || typ == conn.TypeClickHouse
}
