package sqlexec

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
)

// RowChange 一次待提交/待预览的行级变更。
// Kind 支持 insert / update / delete；defaults 用于 update 时把列设置为 DEFAULT，
// ClickHouse 不支持 DEFAULT 更新，会在预览/应用阶段明确报错。
type RowChange struct {
	Kind     string         `json:"kind"`
	Set      map[string]any `json:"set,omitempty"`
	Defaults []string       `json:"defaults,omitempty"`
	Where    map[string]any `json:"where,omitempty"`
	Columns  []string       `json:"columns,omitempty"`
	Values   []any          `json:"values,omitempty"`
}

// ChangeStatement 单条变更生成的 SQL。
type ChangeStatement struct {
	Index int    `json:"index"`
	Kind  string `json:"kind"`
	SQL   string `json:"sql"`
}

// ChangePreview 行级变更的 SQL 预览结果。
type ChangePreview struct {
	Statements    []ChangeStatement `json:"statements"`
	Summary       string            `json:"summary"`
	Counts        map[string]int    `json:"counts"`
	Transactional bool              `json:"transactional"`
}

// ChangeResult 批量应用中单项变更的执行结果。
type ChangeResult struct {
	Index    int    `json:"index"`
	Kind     string `json:"kind"`
	SQL      string `json:"sql"`
	Status   string `json:"status"` // applied / failed / skipped / rolled_back
	Affected int64  `json:"affected"`
	Error    string `json:"error,omitempty"`
}

// ApplyChangesResult 批量变更整体结果。
// 事务型数据库：任意一项失败即整体回滚（RolledBack=true），后续项标记 skipped；
// ClickHouse：无多语句事务，逐项执行并返回部分失败明细。
type ApplyChangesResult struct {
	Success       bool           `json:"success"`
	Committed     bool           `json:"committed"`
	RolledBack    bool           `json:"rolledBack"`
	Transactional bool           `json:"transactional"`
	Total         int            `json:"total"`
	Applied       int            `json:"applied"`
	Failed        int            `json:"failed"`
	Affected      int64          `json:"affected"`
	ElapsedMs     int64          `json:"elapsedMs"`
	Error         string         `json:"error,omitempty"`
	Results       []ChangeResult `json:"results"`
}

// PreviewRowChanges 根据结构化变更生成等价 SQL（不连接数据库、不执行）。
func (e *Executor) PreviewRowChanges(cfg *conn.ConnConfig, schema, table string, changes []RowChange) (*ChangePreview, error) {
	if cfg == nil {
		return nil, fmt.Errorf("连接配置不能为空")
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("没有待预览的变更")
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(table) == "" {
		return nil, fmt.Errorf("缺少 table 参数")
	}
	qualified := qualify(d, schema, table)
	out := &ChangePreview{
		Statements:    make([]ChangeStatement, 0, len(changes)),
		Counts:        map[string]int{"insert": 0, "update": 0, "delete": 0},
		Transactional: cfg.Type != conn.TypeClickHouse,
	}
	for i, ch := range changes {
		q, kind, err := buildRowChangeSQL(d, cfg.Type, qualified, ch)
		if err != nil {
			return nil, fmt.Errorf("第 %d 项变更无效：%w", i+1, err)
		}
		out.Statements = append(out.Statements, ChangeStatement{Index: i, Kind: kind, SQL: q})
		out.Counts[kind]++
	}
	out.Summary = fmt.Sprintf("%d 条新增、%d 条更新、%d 条删除",
		out.Counts["insert"], out.Counts["update"], out.Counts["delete"])
	return out, nil
}

// ApplyRowChanges 批量应用行级变更。
// 返回值 err 表示参数校验/连接建立等前置错误；执行阶段的错误写入 ApplyChangesResult，
// 便于前端展示逐项明细。事务型数据库按整体事务提交，失败自动回滚。
func (e *Executor) ApplyRowChanges(ctx context.Context, cfg *conn.ConnConfig, schema, table string, changes []RowChange) (*ApplyChangesResult, error) {
	if cfg == nil {
		return nil, fmt.Errorf("连接配置不能为空")
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("没有待应用的变更")
	}
	if strings.TrimSpace(table) == "" {
		return nil, fmt.Errorf("缺少 table 参数")
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, err
	}
	qualified := qualify(d, schema, table)
	start := time.Now()
	out := &ApplyChangesResult{
		Total:         len(changes),
		Transactional: cfg.Type != conn.TypeClickHouse,
		Results:       make([]ChangeResult, len(changes)),
	}

	// 构建所有 SQL，并做参数校验；任何一项不合法都不执行任何语句。
	queries := make([]string, len(changes))
	kinds := make([]string, len(changes))
	var chMeta map[string]dialect.ColumnMeta
	if cfg.Type == conn.TypeClickHouse {
		chMeta = e.chColumnTypes(ctx, cfg, schema, table)
	}
	for i, ch := range changes {
		// ClickHouse mutation / INSERT 需要把 RFC3339 时间归一成可解析格式
		if cfg.Type == conn.TypeClickHouse && chMeta != nil {
			ch = normalizeRowChangeForClickHouse(chMeta, ch)
		}
		q, kind, err := buildRowChangeSQL(d, cfg.Type, qualified, ch)
		if err != nil {
			return nil, fmt.Errorf("第 %d 项变更无效：%w", i+1, err)
		}
		queries[i] = q
		kinds[i] = kind
		out.Results[i] = ChangeResult{Index: i, Kind: kind, SQL: q, Status: "pending"}
	}

	if cfg.Type == conn.TypeClickHouse {
		// ClickHouse 不支持多语句事务，逐项执行并保留部分成功明细。
		for i, q := range queries {
			res, err := e.Exec(ctx, cfg, q)
			item := &out.Results[i]
			if err != nil {
				item.Status = "failed"
				item.Error = err.Error()
				out.Failed++
				continue
			}
			item.Status = "applied"
			item.Affected = res.Affected
			out.Applied++
			out.Affected += res.Affected
		}
		out.Success = out.Failed == 0
		out.Committed = out.Applied > 0 && out.Failed == 0
		out.ElapsedMs = time.Since(start).Milliseconds()
		return out, nil
	}

	sess, cleanup, err := e.session(ctx, cfg, nil)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	tx, err := sess.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	for i, q := range queries {
		res, err := tx.ExecContext(ctx, q)
		if err != nil {
			_ = tx.Rollback()
			out.Results[i].Status = "failed"
			out.Results[i].Error = err.Error()
			out.Failed = 1
			for j := 0; j < i; j++ {
				if out.Results[j].Status == "applied" {
					out.Results[j].Status = "rolled_back"
					out.Results[j].Error = "事务已回滚，本项变更未生效"
				}
			}
			for j := i + 1; j < len(out.Results); j++ {
				out.Results[j].Status = "skipped"
				out.Results[j].Error = "前一项失败，事务已回滚，本项未执行"
			}
			out.RolledBack = true
			out.Success = false
			out.Committed = false
			out.Applied = 0
			out.Affected = 0
			out.Error = fmt.Sprintf("第 %d 项执行失败，已回滚全部变更：%v", i+1, err)
			out.ElapsedMs = time.Since(start).Milliseconds()
			return out, nil
		}
		affected, _ := res.RowsAffected()
		out.Results[i].Status = "applied"
		out.Results[i].Affected = affected
		out.Applied++
		out.Affected += affected
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		out.Success = false
		out.Committed = false
		out.RolledBack = true
		out.Applied = 0
		out.Affected = 0
		out.Error = fmt.Sprintf("提交事务失败，已回滚：%v", err)
		for i := range out.Results {
			if out.Results[i].Status == "applied" {
				out.Results[i].Status = "failed"
				out.Results[i].Error = "事务提交失败"
			}
		}
		out.Failed = len(out.Results)
		out.ElapsedMs = time.Since(start).Milliseconds()
		return out, nil
	}
	out.Success = true
	out.Committed = true
	out.ElapsedMs = time.Since(start).Milliseconds()
	return out, nil
}

func normalizeRowChangeForClickHouse(meta map[string]dialect.ColumnMeta, ch RowChange) RowChange {
	cp := ch
	if len(ch.Set) > 0 {
		cp.Set = chNormalizeTimeMap(meta, ch.Set)
	}
	if len(ch.Where) > 0 {
		cp.Where = chNormalizeTimeMap(meta, ch.Where)
	}
	if len(ch.Columns) > 0 && len(ch.Values) > 0 {
		cols := append([]string(nil), ch.Columns...)
		vals := append([]any(nil), ch.Values...)
		for i, c := range cols {
			if i < len(vals) {
				vals[i] = chNormalizeTimeValue(meta, c, vals[i])
			}
		}
		cp.Columns = cols
		cp.Values = vals
	}
	return cp
}

func buildRowChangeSQL(d dialect.Dialect, cfgType conn.ConnType, qualified string, ch RowChange) (string, string, error) {
	kind := strings.ToLower(strings.TrimSpace(ch.Kind))
	switch kind {
	case "insert":
		if len(ch.Columns) == 0 {
			return "", "", fmt.Errorf("INSERT 缺少列清单")
		}
		if len(ch.Columns) != len(ch.Values) {
			return "", "", fmt.Errorf("列与值数量不一致（列 %d 个，值 %d 个）", len(ch.Columns), len(ch.Values))
		}
		seen := map[string]bool{}
		for _, c := range ch.Columns {
			if strings.TrimSpace(c) == "" {
				return "", "", fmt.Errorf("列名不能为空")
			}
			if seen[c] {
				return "", "", fmt.Errorf("INSERT 列 %q 重复", c)
			}
			seen[c] = true
		}
		if cfgType == conn.TypeClickHouse {
			return buildClickHouseInsert(d, qualified, ch.Columns, ch.Values), kind, nil
		}
		return buildInsert(d, qualified, ch.Columns, ch.Values), kind, nil
	case "update":
		if len(ch.Where) == 0 {
			return "", "", fmt.Errorf("UPDATE 缺少 WHERE 条件")
		}
		if len(ch.Set) == 0 && len(ch.Defaults) == 0 {
			return "", "", fmt.Errorf("没有要更新的字段")
		}
		defSeen := map[string]bool{}
		defs := make([]string, 0, len(ch.Defaults))
		for _, c := range ch.Defaults {
			if strings.TrimSpace(c) == "" {
				return "", "", fmt.Errorf("默认值列名不能为空")
			}
			if _, exists := ch.Set[c]; exists {
				return "", "", fmt.Errorf("列 %q 同时出现在 set 与 defaults 中", c)
			}
			if defSeen[c] {
				continue
			}
			defSeen[c] = true
			defs = append(defs, c)
		}
		sort.Strings(defs)
		if cfgType == conn.TypeClickHouse {
			if len(defs) > 0 {
				return "", "", fmt.Errorf("ClickHouse 不支持设置为 DEFAULT 的更新")
			}
			return buildClickHouseUpdate(d, qualified, ch.Set, ch.Where), kind, nil
		}
		return buildUpdateWithDefaults(d, qualified, ch.Set, defs, ch.Where), kind, nil
	case "delete":
		if len(ch.Where) == 0 {
			return "", "", fmt.Errorf("DELETE 缺少 WHERE 条件")
		}
		if cfgType == conn.TypeClickHouse {
			return buildClickHouseDelete(d, qualified, ch.Where), kind, nil
		}
		return buildDelete(d, qualified, ch.Where), kind, nil
	default:
		return "", "", fmt.Errorf("不支持的变更类型 %q（仅支持 insert/update/delete）", ch.Kind)
	}
}
