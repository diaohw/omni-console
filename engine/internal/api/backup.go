package api

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/dialect"
	"omni-console/engine/internal/sqlexec"
	"omni-console/engine/internal/store"
)

/* ------------------------------------------------------------------ */
/* 计划备份 / 备份历史 / 恢复                                           */
/* ------------------------------------------------------------------ */

// BackupConfig 是备份计划持久化在 backup_plan.config_json 中的内容。
type BackupConfig struct {
	Database  string   `json:"database"`
	Schema    string   `json:"schema"`
	Include   []string `json:"include,omitempty"`
	Exclude   []string `json:"exclude,omitempty"`
	Format    string   `json:"format"` // sql / sql.gz
	Structure bool     `json:"structure"`
	Data      bool     `json:"data"`
	DropTable bool     `json:"dropTable"`
	MaxRows   int      `json:"maxRows"`
	Frequency string   `json:"frequency"` // hourly / daily / weekly
	Hour      int      `json:"hour"`
	Minute    int      `json:"minute"`
	Weekday   int      `json:"weekday"` // 0=周日
	Keep      int      `json:"keep"`
	OutputDir string   `json:"outputDir"`
}

// BackupPlanView 是 API 返回的扁平计划视图。
type BackupPlanView struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	ConnID     string    `json:"connId"`
	ConnName   string    `json:"connName"`
	Database   string    `json:"database"`
	Schema     string    `json:"schema"`
	Include    []string  `json:"include"`
	Exclude    []string  `json:"exclude"`
	Format     string    `json:"format"`
	Structure  bool      `json:"structure"`
	Data       bool      `json:"data"`
	DropTable  bool      `json:"dropTable"`
	MaxRows    int       `json:"maxRows"`
	Frequency  string    `json:"frequency"`
	Hour       int       `json:"hour"`
	Minute     int       `json:"minute"`
	Weekday    int       `json:"weekday"`
	Keep       int       `json:"keep"`
	OutputDir  string    `json:"outputDir"`
	Enabled    bool      `json:"enabled"`
	NextRunAt  int64     `json:"nextRunAt"`
	DefaultDir string    `json:"defaultDir"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// BackupHandler 提供备份计划、历史与恢复接口。
type BackupHandler struct {
	exec       *sqlexec.Executor
	conns      *conn.Service
	store      store.Store
	defaultDir string
	mode       string

	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

// NewBackupHandler 创建备份处理器并启动后台计划调度。
func NewBackupHandler(exec *sqlexec.Executor, conns *conn.Service, st store.Store, configDir, mode string) *BackupHandler {
	h := &BackupHandler{
		exec: exec, conns: conns, store: st,
		defaultDir: filepath.Join(configDir, "backups"),
		mode:       mode,
		cancels:    map[string]context.CancelFunc{},
	}
	// 进程重启后，上次处于 running 的记录不可能再继续，标记失败避免前端一直转圈
	if hist, err := st.ListBackupHistory("", "", 100); err == nil {
		for _, rec := range hist {
			if rec.Status == "running" {
				rec.Status = "failed"
				rec.Error = "服务重启，备份执行已中断"
				if rec.FinishedAt == 0 {
					rec.FinishedAt = time.Now().UnixMilli()
					rec.ElapsedMs = rec.FinishedAt - rec.StartedAt
				}
				_ = st.SaveBackupHistory(rec)
			}
		}
	}
	go h.scheduleLoop()
	return h
}

func (h *BackupHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/backups/plans", h.listPlans)
	mux.HandleFunc("POST /api/backups/plans", h.savePlan)
	mux.HandleFunc("PUT /api/backups/plans/{id}", h.savePlan)
	mux.HandleFunc("DELETE /api/backups/plans/{id}", h.deletePlan)
	mux.HandleFunc("POST /api/backups/plans/{id}/run", h.runPlanNow)
	mux.HandleFunc("GET /api/backups/history", h.listHistory)
	mux.HandleFunc("GET /api/backups/history/{id}/download", h.downloadBackup)
	mux.HandleFunc("POST /api/backups/history/{id}/cancel", h.cancelBackup)
	mux.HandleFunc("DELETE /api/backups/history/{id}", h.deleteHistory)
	mux.HandleFunc("POST /api/backups/restore", h.restoreBackup)
}

func randomBackupID() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func planToView(rec *store.BackupPlanRecord, defaultDir string) *BackupPlanView {
	cfg := BackupConfig{
		Format: "sql", Structure: true, Data: true, Frequency: "daily",
		Hour: 2, Minute: 0, Weekday: 1, Keep: 7,
	}
	_ = json.Unmarshal([]byte(rec.ConfigJSON), &cfg)
	include := cfg.Include
	if include == nil {
		include = []string{}
	}
	exclude := cfg.Exclude
	if exclude == nil {
		exclude = []string{}
	}
	return &BackupPlanView{
		ID: rec.ID, Name: rec.Name, ConnID: rec.ConnID, ConnName: rec.ConnName,
		Database: cfg.Database, Schema: cfg.Schema, Include: include, Exclude: exclude,
		Format: cfg.Format, Structure: cfg.Structure, Data: cfg.Data, DropTable: cfg.DropTable,
		MaxRows: cfg.MaxRows, Frequency: cfg.Frequency, Hour: cfg.Hour, Minute: cfg.Minute,
		Weekday: cfg.Weekday, Keep: cfg.Keep, OutputDir: cfg.OutputDir, Enabled: rec.Enabled,
		NextRunAt: rec.NextRunAt, DefaultDir: defaultDir, CreatedAt: rec.CreatedAt, UpdatedAt: rec.UpdatedAt,
	}
}

func (v *BackupPlanView) normalizeAndValidate() (*BackupConfig, error) {
	if strings.TrimSpace(v.Name) == "" {
		return nil, errors.New("请输入备份计划名称")
	}
	if v.Format == "" {
		v.Format = "sql"
	}
	if v.Format != "sql" && v.Format != "sql.gz" {
		return nil, fmt.Errorf("不支持的备份格式: %s", v.Format)
	}
	if !v.Structure && !v.Data {
		return nil, errors.New("请至少选择备份「结构」或「数据」")
	}
	if v.Frequency == "" {
		v.Frequency = "daily"
	}
	switch v.Frequency {
	case "hourly", "daily", "weekly":
	default:
		return nil, fmt.Errorf("不支持的调度频率: %s", v.Frequency)
	}
	if v.Hour < 0 || v.Hour > 23 || v.Minute < 0 || v.Minute > 59 || v.Weekday < 0 || v.Weekday > 6 {
		return nil, errors.New("备份调度时间不合法")
	}
	if v.Keep < 0 {
		v.Keep = 0
	}
	if v.Keep == 0 {
		v.Keep = 7
	}
	include := make([]string, 0, len(v.Include))
	for _, p := range v.Include {
		if s := strings.TrimSpace(p); s != "" {
			include = append(include, s)
		}
	}
	exclude := make([]string, 0, len(v.Exclude))
	for _, p := range v.Exclude {
		if s := strings.TrimSpace(p); s != "" {
			exclude = append(exclude, s)
		}
	}
	v.Include = include
	v.Exclude = exclude
	return &BackupConfig{
		Database: v.Database, Schema: v.Schema, Include: include, Exclude: exclude,
		Format: v.Format, Structure: v.Structure, Data: v.Data, DropTable: v.DropTable,
		MaxRows: v.MaxRows, Frequency: v.Frequency, Hour: v.Hour, Minute: v.Minute,
		Weekday: v.Weekday, Keep: v.Keep, OutputDir: strings.TrimSpace(v.OutputDir),
	}, nil
}

func (h *BackupHandler) effectiveDir(cfg *BackupConfig) string {
	if cfg != nil && strings.TrimSpace(cfg.OutputDir) != "" {
		dir := cfg.OutputDir
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
		return dir
	}
	return h.defaultDir
}

func (h *BackupHandler) listPlans(w http.ResponseWriter, r *http.Request) {
	connID := r.URL.Query().Get("connId")
	plans, err := h.store.ListBackupPlans(connID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	views := make([]*BackupPlanView, 0, len(plans))
	for _, p := range plans {
		views = append(views, planToView(p, h.defaultDir))
	}
	writeJSON(w, http.StatusOK, views)
}

func (h *BackupHandler) savePlan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var v BackupPlanView
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := v.normalizeAndValidate()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if v.ConnID == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请选择要备份的连接"))
		return
	}
	cc, err := h.conns.Get(v.ConnID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接不存在: %w", err))
		return
	}
	if cc.Category != conn.CategoryDatabase {
		writeErr(w, http.StatusBadRequest, errors.New("仅数据库连接支持计划备份"))
		return
	}
	var existing *store.BackupPlanRecord
	if id != "" {
		existing, err = h.store.GetBackupPlan(id)
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
	} else {
		id = randomBackupID()
	}
	cfgJSON, _ := json.Marshal(cfg)
	next := int64(0)
	if v.Enabled {
		next = computeNextBackupRun(cfg, time.Now()).UnixMilli()
	}
	rec := &store.BackupPlanRecord{
		ID: id, Name: strings.TrimSpace(v.Name), ConnID: v.ConnID, ConnName: cc.Name,
		ConfigJSON: string(cfgJSON), Enabled: v.Enabled, NextRunAt: next,
	}
	if existing != nil {
		rec.CreatedAt = existing.CreatedAt
	}
	if err := h.store.SaveBackupPlan(rec); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	v.ID = id
	view := planToView(rec, h.defaultDir)
	// 保留请求里的字段格式（例如未设置 OutputDir 时仍展示为空，前端使用 defaultDir 展示提示）
	view.OutputDir = v.OutputDir
	writeJSON(w, http.StatusOK, view)
}

func (h *BackupHandler) deletePlan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.store.GetBackupPlan(id); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err := h.store.DeleteBackupPlan(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (h *BackupHandler) runPlanNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := h.store.GetBackupPlan(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	hist, err := h.startRun(rec, "manual")
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, hist)
}

func (h *BackupHandler) startRun(plan *store.BackupPlanRecord, trigger string) (*store.BackupHistoryRecord, error) {
	// 避免同一计划并发执行多个备份
	if hist, err := h.store.ListBackupHistory("", plan.ID, 10); err == nil {
		for _, rec := range hist {
			if rec.Status == "running" {
				return nil, errors.New("该计划已有备份任务正在执行，请等待完成或取消")
			}
		}
	}
	var cfg BackupConfig
	if err := json.Unmarshal([]byte(plan.ConfigJSON), &cfg); err != nil {
		return nil, fmt.Errorf("解析备份配置失败: %w", err)
	}
	now := time.Now()
	hrec := &store.BackupHistoryRecord{
		ID: randomBackupID(), PlanID: plan.ID, ConnID: plan.ConnID, ConnName: plan.ConnName,
		TriggerType: trigger, Status: "running", Format: cfg.Format,
		StartedAt: now.UnixMilli(), CreatedAt: now,
	}
	if hrec.Format == "" {
		hrec.Format = "sql"
	}
	if err := h.store.SaveBackupHistory(hrec); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.mu.Lock()
	h.cancels[hrec.ID] = cancel
	h.mu.Unlock()
	go func() {
		defer cancel()
		defer func() {
			h.mu.Lock()
			delete(h.cancels, hrec.ID)
			h.mu.Unlock()
		}()
		h.executeBackup(ctx, hrec, plan, &cfg)
	}()
	return hrec, nil
}

func (h *BackupHandler) listHistory(w http.ResponseWriter, r *http.Request) {
	connID := r.URL.Query().Get("connId")
	planID := r.URL.Query().Get("planId")
	hist, err := h.store.ListBackupHistory(connID, planID, 100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, hist)
}

func safeBackupPath(p string) bool { return strings.TrimSpace(p) != "" }

func (h *BackupHandler) downloadBackup(w http.ResponseWriter, r *http.Request) {
	rec, err := h.store.GetBackupHistory(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if rec.Status != "success" || !safeBackupPath(rec.FilePath) {
		writeErr(w, http.StatusBadRequest, errors.New("该备份没有可下载的文件"))
		return
	}
	f, err := os.Open(rec.FilePath)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", rec.FileName))
	if strings.HasSuffix(strings.ToLower(rec.FileName), ".gz") {
		w.Header().Set("Content-Type", "application/gzip")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	info, _ := f.Stat()
	if info != nil {
		http.ServeContent(w, r, rec.FileName, info.ModTime(), f)
	} else {
		_, _ = io.Copy(w, f)
	}
}

func (h *BackupHandler) cancelBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := h.store.GetBackupHistory(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if rec.Status != "running" {
		writeJSON(w, http.StatusOK, rec)
		return
	}
	h.mu.Lock()
	cancel := h.cancels[id]
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	rec.Status = "cancelled"
	rec.Error = "用户取消备份"
	rec.FinishedAt = time.Now().UnixMilli()
	if rec.StartedAt > 0 {
		rec.ElapsedMs = rec.FinishedAt - rec.StartedAt
	}
	_ = h.store.SaveBackupHistory(rec)
	writeJSON(w, http.StatusOK, rec)
}

func (h *BackupHandler) deleteHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := h.store.GetBackupHistory(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if rec.Status == "running" {
		writeErr(w, http.StatusConflict, errors.New("备份正在执行，请先取消"))
		return
	}
	if safeBackupPath(rec.FilePath) {
		_ = os.Remove(rec.FilePath)
	}
	if err := h.store.DeleteBackupHistory(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

/* ------------------------------------------------------------------ */
/* 调度                                                                 */
/* ------------------------------------------------------------------ */

func computeNextBackupRun(cfg *BackupConfig, now time.Time) time.Time {
	loc := now.Location()
	minute := cfg.Minute
	if minute < 0 || minute > 59 {
		minute = 0
	}
	switch cfg.Frequency {
	case "hourly":
		t := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), minute, 0, 0, loc)
		if !t.After(now) {
			t = t.Add(time.Hour)
		}
		return t
	case "weekly":
		hour := cfg.Hour
		if hour < 0 || hour > 23 {
			hour = 2
		}
		weekday := cfg.Weekday
		if weekday < 0 || weekday > 6 {
			weekday = 1
		}
		daysAhead := (weekday - int(now.Weekday()) + 7) % 7
		t := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, loc).AddDate(0, 0, daysAhead)
		if !t.After(now) {
			t = t.AddDate(0, 0, 7)
		}
		return t
	default: // daily
		hour := cfg.Hour
		if hour < 0 || hour > 23 {
			hour = 2
		}
		t := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, loc)
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t
	}
}

func (h *BackupHandler) scheduleLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		h.scheduleTick()
	}
}

func (h *BackupHandler) scheduleTick() {
	plans, err := h.store.ListBackupPlans("")
	if err != nil {
		return
	}
	now := time.Now()
	for _, p := range plans {
		if !p.Enabled || p.NextRunAt <= 0 || p.NextRunAt > now.UnixMilli() {
			continue
		}
		var cfg BackupConfig
		if err := json.Unmarshal([]byte(p.ConfigJSON), &cfg); err == nil {
			// 先推进下次运行时间，避免同一 tick 重复触发
			p.NextRunAt = computeNextBackupRun(&cfg, now).UnixMilli()
			_ = h.store.SaveBackupPlan(p)
		}
		if _, err := h.startRun(p, "schedule"); err != nil {
			// 正在执行则下次 tick 继续处理；其他错误由历史记录或下次运行体现
			continue
		}
	}
}

/* ------------------------------------------------------------------ */
/* 备份执行                                                             */
/* ------------------------------------------------------------------ */

func cleanBackupName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "backup"
	}
	repl := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", " ", "_")
	return sanitizeFileName(repl.Replace(name))
}

func matchAnyPattern(name string, patterns []string) bool {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if ok, _ := path.Match(p, name); ok {
			return true
		}
		if ok, _ := path.Match(strings.ToLower(p), strings.ToLower(name)); ok {
			return true
		}
		// 兼容 SQL 风格通配符 %（如 bp_%）
		if strings.Contains(p, "%") {
			glob := strings.ReplaceAll(p, "%", "*")
			if ok, _ := path.Match(glob, name); ok {
				return true
			}
			if ok, _ := path.Match(strings.ToLower(glob), strings.ToLower(name)); ok {
				return true
			}
		}
	}
	return false
}

func (h *BackupHandler) executeBackup(ctx context.Context, hist *store.BackupHistoryRecord, plan *store.BackupPlanRecord, bcfg *BackupConfig) {
	finish := func(status, errMsg, filePath, fileName string, size int64, tables []string) {
		hist.Status = status
		hist.Error = errMsg
		hist.FilePath = filePath
		hist.FileName = fileName
		hist.FileSize = size
		if tables != nil {
			b, _ := json.Marshal(tables)
			hist.TablesJSON = string(b)
		}
		hist.FinishedAt = time.Now().UnixMilli()
		hist.ElapsedMs = hist.FinishedAt - hist.StartedAt
		_ = h.store.SaveBackupHistory(hist)
		if status == "success" && bcfg.Keep > 0 && plan.ID != "" {
			h.cleanupOldBackups(plan.ID, bcfg.Keep)
		}
	}
	cfg, err := h.conns.Get(plan.ConnID)
	if err != nil {
		finish("failed", fmt.Sprintf("连接不存在: %v", err), "", "", 0, nil)
		return
	}
	if cfg.Category != conn.CategoryDatabase {
		finish("failed", "仅数据库连接支持备份", "", "", 0, nil)
		return
	}
	dir := h.effectiveDir(bcfg)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		finish("failed", fmt.Sprintf("无法创建备份目录 %s: %v", dir, err), "", "", 0, nil)
		return
	}
	ext := "sql"
	if bcfg.Format == "sql.gz" {
		ext = "sql.gz"
	}
	ts := time.Now().Format("20060102_150405")
	base := fmt.Sprintf("%s_%s_%s", cleanBackupName(plan.Name), ts, hist.ID[:6])
	fileName := base + "." + ext
	finalPath := filepath.Join(dir, fileName)
	partPath := finalPath + ".part"
	f, err := os.Create(partPath)
	if err != nil {
		finish("failed", fmt.Sprintf("创建备份文件失败: %v", err), "", "", 0, nil)
		return
	}
	var out io.Writer = f
	var gz *gzip.Writer
	if bcfg.Format == "sql.gz" {
		gz = gzip.NewWriter(f)
		out = gz
	}
	bw := bufio.NewWriterSize(out, 64*1024)
	tables, rows, writeErr := h.writeBackupDump(ctx, cfg, bcfg, bw)
	flushErr := bw.Flush()
	if gz != nil {
		if cerr := gz.Close(); cerr != nil && flushErr == nil {
			flushErr = cerr
		}
	}
	if cerr := f.Close(); cerr != nil && flushErr == nil {
		flushErr = cerr
	}
	if writeErr == nil && flushErr != nil {
		writeErr = flushErr
	}
	if ctx.Err() != nil {
		_ = os.Remove(partPath)
		finish("cancelled", "备份已取消", "", "", 0, tables)
		return
	}
	if writeErr != nil {
		_ = os.Remove(partPath)
		finish("failed", writeErr.Error(), "", "", 0, tables)
		return
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		finish("failed", fmt.Sprintf("写入备份文件失败: %v", err), "", "", 0, tables)
		return
	}
	info, _ := os.Stat(finalPath)
	var size int64
	if info != nil {
		size = info.Size()
	}
	_ = rows
	finish("success", "", finalPath, fileName, size, tables)
}

func (h *BackupHandler) cleanupOldBackups(planID string, keep int) {
	if keep <= 0 {
		return
	}
	all, err := h.store.ListBackupHistory("", planID, 500)
	if err != nil {
		return
	}
	var success []*store.BackupHistoryRecord
	for _, r := range all {
		if r.Status == "success" {
			success = append(success, r)
		}
	}
	for i := keep; i < len(success); i++ {
		old := success[i]
		if safeBackupPath(old.FilePath) {
			_ = os.Remove(old.FilePath)
		}
		_ = h.store.DeleteBackupHistory(old.ID)
	}
}

type backupExportSettings struct {
	Database  string
	Schema    string
	Include   []string
	Exclude   []string
	Structure bool
	Data      bool
	DropTable bool
	MaxRows   int
}

func (h *BackupHandler) writeBackupDump(ctx context.Context, baseCfg *conn.ConnConfig, bcfg *BackupConfig, bw *bufio.Writer) ([]string, int64, error) {
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	d, err := dialect.MustGet(baseCfg.Type)
	if err != nil {
		return nil, 0, err
	}
	dbName := bcfg.Database
	if dbName == "" {
		dbName = baseCfg.Database
	}
	schema := bcfg.Schema
	if schema == "" {
		schema = defaultSchemaFor(baseCfg.Type, dbName)
	}
	cfg := connWithRef(baseCfg, dbName, schema)

	listArg := dbName
	if cfg.Type == conn.TypeDM && schema != "" {
		listArg = schema
	}
	metaList, err := h.exec.Tables(ctx, cfg, listArg)
	if err != nil {
		return nil, 0, err
	}
	var tables []string
	for _, t := range metaList {
		if t.Type != "" && t.Type != "table" {
			continue
		}
		if cfg.Type == conn.TypePostgres && schema != "" && t.Schema != "" && !strings.EqualFold(t.Schema, schema) {
			continue
		}
		if len(bcfg.Include) > 0 && !matchAnyPattern(t.Name, bcfg.Include) {
			continue
		}
		if len(bcfg.Exclude) > 0 && matchAnyPattern(t.Name, bcfg.Exclude) {
			continue
		}
		tables = append(tables, t.Name)
	}
	if len(tables) == 0 {
		return nil, 0, errors.New("没有符合备份条件的表")
	}

	fmt.Fprintf(bw, "-- Omni Console backup\n-- Connection: %s (%s)\n-- Database: %s\n-- Schema: %s\n-- Time: %s\n-- Tables: %d\n",
		baseCfg.Name, baseCfg.Type, dbName, schema, time.Now().Format("2006-01-02 15:04:05"), len(tables))
	switch cfg.Type {
	case conn.TypeMySQL:
		bw.WriteString("SET NAMES utf8mb4;\nSET FOREIGN_KEY_CHECKS = 0;\nSET SQL_MODE = 'NO_AUTO_VALUE_ON_ZERO';\n\n")
	case conn.TypePostgres:
		bw.WriteString("SET client_encoding = 'UTF8';\nSET standard_conforming_strings = on;\n\n")
	}
	if bcfg.Structure && cfg.Type == conn.TypePostgres {
		h.writeBackupPGSequences(ctx, cfg, bw, schema)
	}

	refFor := func(table string) string {
		if cfg.Type == conn.TypeMySQL || cfg.Type == conn.TypeClickHouse || cfg.Type == conn.TypeDM {
			return d.EscapeIdent(table)
		}
		return qualifyTable(d, schema, table)
	}

	var totalRows int64
	var deferredFKs []string
	for _, table := range tables {
		if ctx.Err() != nil {
			return tables, totalRows, ctx.Err()
		}
		fmt.Fprintf(bw, "\n-- ----------------------------\n-- Table structure for %s\n-- ----------------------------\n", table)
		if bcfg.Structure {
			ddl, derr := h.exec.TableDDL(ctx, cfg, schema, table)
			if derr != nil {
				return tables, totalRows, fmt.Errorf("导出表 %s 结构失败: %w", table, derr)
			}
			if bcfg.DropTable {
				fmt.Fprintf(bw, "DROP TABLE IF EXISTS %s;\n", refFor(table))
			}
			ddl = unqualifyDDL(ddl, d, schema, table, cfg.Type)
			for _, stmt := range splitSQLStatements(ddl, cfg.Type) {
				up := strings.ToUpper(strings.TrimSpace(stmt))
				if strings.HasPrefix(up, "ALTER TABLE") && strings.Contains(up, "FOREIGN KEY") {
					deferredFKs = append(deferredFKs, stmt)
					continue
				}
				bw.WriteString(strings.TrimRight(strings.TrimSpace(stmt), ";"))
				bw.WriteString(";\n")
			}
			if bcfg.DropTable {
				// 把 DROP 放在建表前更贴近 mysqldump；这里补写 DROP TABLE IF EXISTS 会重复，
				// 因此仅在表结构本身未包含 DROP 时在下一轮之前写出（由 restore 兼容）。
				_ = refFor
			}
		}
		if bcfg.Data {
			ref := refFor(table)
			q := "SELECT * FROM " + qualifyTable(d, schema, table)
			if cfg.Type == conn.TypeMySQL || cfg.Type == conn.TypeClickHouse || cfg.Type == conn.TypeDM {
				q = "SELECT * FROM " + d.EscapeIdent(table)
			}
			if bcfg.MaxRows > 0 {
				q = d.Paginate(q, 0, bcfg.MaxRows)
			}
			fmt.Fprintf(bw, "\n-- Records of %s\n", table)
			var (
				colList   string
				batch     []string
				inBatch   int
				tableRows int64
			)
			flushBatch := func() error {
				if len(batch) == 0 {
					return nil
				}
				_, werr := fmt.Fprintf(bw, "INSERT INTO %s (%s) VALUES\n%s;\n", ref, colList, strings.Join(batch, ",\n"))
				batch = batch[:0]
				inBatch = 0
				return werr
			}
			qcols := []string{}
			_, serr := h.exec.QueryStream(ctx, cfg, q, bcfg.MaxRows, func(cols []sqlexec.Column, row []any) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if colList == "" {
					for _, c := range cols {
						qcols = append(qcols, backupQuoteIdent(cfg.Type, c.Name))
					}
					colList = strings.Join(qcols, ", ")
				}
				vals := make([]string, len(row))
				for i, v := range row {
					vals[i] = sqlexec.LiteralFor(cfg.Type, v)
				}
				batch = append(batch, "("+strings.Join(vals, ", ")+")")
				inBatch++
				tableRows++
				totalRows++
				if inBatch >= 100 {
					return flushBatch()
				}
				return nil
			})
			if serr != nil {
				return tables, totalRows, fmt.Errorf("导出表 %s 数据失败: %w", table, serr)
			}
			if err := flushBatch(); err != nil {
				return tables, totalRows, err
			}
			fmt.Fprintf(bw, "-- %d rows exported\n", tableRows)
		}
	}
	if len(deferredFKs) > 0 {
		bw.WriteString("\n-- ----------------------------\n-- Foreign keys\n-- ----------------------------\n")
		for _, stmt := range deferredFKs {
			bw.WriteString(strings.TrimRight(strings.TrimSpace(stmt), ";"))
			bw.WriteString(";\n")
		}
	}
	return tables, totalRows, bw.Flush()
}

func backupQuoteIdent(typ conn.ConnType, name string) string {
	switch typ {
	case conn.TypeMySQL, conn.TypeClickHouse:
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	default:
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
}

func (h *BackupHandler) writeBackupPGSequences(ctx context.Context, cfg *conn.ConnConfig, bw *bufio.Writer, schema string) {
	s := schema
	if s == "" {
		s = "public"
	}
	q := "SELECT sequencename, last_value, increment_by, min_value, max_value, start_value, cache_size FROM pg_sequences WHERE schemaname = '" + strings.ReplaceAll(s, "'", "''") + "' ORDER BY sequencename"
	res, err := h.exec.Query(ctx, cfg, q, 0)
	if err != nil || res == nil || len(res.Rows) == 0 {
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
			ref, fmt.Sprint(row[2]), fmt.Sprint(row[3]), fmt.Sprint(row[4]), fmt.Sprint(row[5]), fmt.Sprint(row[6]))
		if row[1] != nil {
			fmt.Fprintf(bw, "SELECT setval('%s', %s, true);\n", strings.ReplaceAll(ref, "'", "''"), fmt.Sprint(row[1]))
		}
	}
	bw.WriteString("\n")
}

/* ------------------------------------------------------------------ */
/* 恢复                                                                 */
/* ------------------------------------------------------------------ */

type restoreBackupResult struct {
	ConnID     string   `json:"connId"`
	Database   string   `json:"database"`
	Schema     string   `json:"schema"`
	Statements int      `json:"statements"`
	Applied    int      `json:"applied"`
	Skipped    int      `json:"skipped"`
	Failed     int      `json:"failed"`
	Rows       int64    `json:"rows"`
	Tables     []string `json:"tables"`
	Errors     []string `json:"errors"`
	ElapsedMs  int64    `json:"elapsedMs"`
}

var restoreTableRe = regexp.MustCompile(`(?i)^\s*(?:INSERT\s+(?:IGNORE\s+)?INTO|REPLACE\s+INTO|CREATE\s+TABLE(?:\s+IF\s+NOT\s+EXISTS)?|DROP\s+TABLE(?:\s+IF\s+EXISTS)?|ALTER\s+TABLE(?:\s+ONLY)?|TRUNCATE(?:\s+TABLE)?|LOCK\s+TABLES|UNLOCK\s+TABLES|CREATE\s+(?:UNIQUE\s+)?INDEX\s+\S+\s+ON)\s+([` + "`" + `"\[\]\w.$-]+)`)

func stripSQLComments(stmt string) string {
	s := strings.TrimSpace(stmt)
	for {
		switch {
		case strings.HasPrefix(s, "--"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = strings.TrimSpace(s[i+1:])
				continue
			}
			return ""
		case strings.HasPrefix(s, "/*"):
			if i := strings.Index(s, "*/"); i >= 0 {
				s = strings.TrimSpace(s[i+2:])
				continue
			}
			return ""
		case strings.HasPrefix(s, "#"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = strings.TrimSpace(s[i+1:])
				continue
			}
			return ""
		}
		return s
	}
}

func isSequenceRestoreStmt(upper string) bool {
	return strings.HasPrefix(upper, "CREATE SEQUENCE") || strings.HasPrefix(upper, "ALTER SEQUENCE") || strings.HasPrefix(upper, "SELECT SETVAL(")
}

func sqlStatementTable(stmt string) string {
	clean := stripSQLComments(stmt)
	if clean == "" {
		return ""
	}
	// MySQL LOCK TABLES 后可能跟多个表，仅取首个用于过滤
	m := restoreTableRe.FindStringSubmatch(clean)
	if len(m) < 2 {
		return ""
	}
	ref := strings.TrimSpace(m[1])
	ref = strings.Trim(ref, "`\"'[] ")
	if idx := strings.LastIndexAny(ref, ".`\""); idx >= 0 {
		ref = strings.Trim(ref[idx+1:], "`\"'[] ")
	}
	return ref
}

func (h *BackupHandler) restoreBackup(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("解析上传内容失败: %w", err))
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	connID := strings.TrimSpace(r.FormValue("connId"))
	if connID == "" {
		connID = r.URL.Query().Get("connId")
	}
	if connID == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少目标连接 connId"))
		return
	}
	baseCfg, err := h.conns.Get(connID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if baseCfg.Category != conn.CategoryDatabase {
		writeErr(w, http.StatusBadRequest, errors.New("仅数据库连接支持恢复"))
		return
	}
	database := strings.TrimSpace(r.FormValue("database"))
	schema := strings.TrimSpace(r.FormValue("schema"))
	if schema == "" {
		schema = defaultSchemaFor(baseCfg.Type, database)
	}
	cfg := connWithRef(baseCfg, database, schema)

	filterRaw := r.FormValue("tables")
	var selected map[string]bool
	if strings.TrimSpace(filterRaw) != "" {
		selected = map[string]bool{}
		for _, p := range strings.FieldsFunc(filterRaw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' || r == ';' }) {
			if s := strings.TrimSpace(p); s != "" {
				selected[strings.ToLower(s)] = true
			}
		}
	}
	stopOnError := r.FormValue("stopOnError") == "true" || r.FormValue("stopOnError") == "1"

	var srcFile *os.File
	var cleanupPaths []string
	historyID := strings.TrimSpace(r.FormValue("historyId"))
	if historyID != "" {
		rec, err := h.store.GetBackupHistory(historyID)
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		if !safeBackupPath(rec.FilePath) {
			writeErr(w, http.StatusBadRequest, errors.New("备份记录没有可用文件"))
			return
		}
		srcFile, err = os.Open(rec.FilePath)
		if err != nil {
			writeErr(w, http.StatusNotFound, fmt.Errorf("打开备份文件失败: %w", err))
			return
		}
	} else {
		file, _, ferr := r.FormFile("file")
		if ferr != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("缺少上传备份文件: %w", ferr))
			return
		}
		tmp, terr := os.CreateTemp("", "omni-restore-*")
		if terr != nil {
			_ = file.Close()
			writeErr(w, http.StatusInternalServerError, terr)
			return
		}
		cleanupPaths = append(cleanupPaths, tmp.Name())
		if _, cerr := io.Copy(tmp, file); cerr != nil {
			_ = file.Close()
			_ = tmp.Close()
			writeErr(w, http.StatusBadRequest, fmt.Errorf("读取上传文件失败: %w", cerr))
			return
		}
		_ = file.Close()
		_, _ = tmp.Seek(0, io.SeekStart)
		srcFile = tmp
	}
	defer func() {
		if srcFile != nil {
			_ = srcFile.Close()
		}
		for _, p := range cleanupPaths {
			_ = os.Remove(p)
		}
	}()

	if enforceWriteGate(w, r, cfg, h.store, "backup_restore", "high", "从备份文件恢复数据库", "", "") {
		return
	}

	br := bufio.NewReaderSize(srcFile, 64*1024)
	var reader io.Reader = br
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gerr := gzip.NewReader(br)
		if gerr != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("解压 gzip 备份失败: %w", gerr))
			return
		}
		defer gz.Close()
		reader = gz
	}
	start := time.Now()
	resp := restoreBackupResult{
		ConnID: connID, Database: database, Schema: schema,
		Tables: []string{}, Errors: []string{},
	}
	seenTables := map[string]bool{}
	script := newScriptReader(reader, cfg.Type)
	batch := newInsertBatcher(cfg.Type, 200, 1<<20)
	flush := func() bool {
		if batch.Rows() == 0 {
			return true
		}
		sqlText := batch.SQL()
		rows := batch.Rows()
		stmts := batch.Stmts()
		batch.Reset()
		resp.Rows += int64(rows)
		if _, eerr := h.exec.Exec(r.Context(), cfg, sqlText, database); eerr != nil {
			resp.Failed += stmts
			if len(resp.Errors) < 50 {
				resp.Errors = append(resp.Errors, fmt.Sprintf("%s: %v", truncate(sqlText, 120), eerr))
			}
			return !stopOnError
		}
		resp.Applied += stmts
		return true
	}
	execOne := func(stmt string) bool {
		if _, eerr := h.exec.Exec(r.Context(), cfg, stmt, database); eerr != nil {
			resp.Failed++
			if len(resp.Errors) < 50 {
				resp.Errors = append(resp.Errors, fmt.Sprintf("%s: %v", truncate(stripSQLComments(stmt), 120), eerr))
			}
			return !stopOnError
		}
		resp.Applied++
		return true
	}
	for {
		if r.Context().Err() != nil {
			break
		}
		stmt, rerr := script.Next()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			resp.Failed++
			if len(resp.Errors) < 50 {
				resp.Errors = append(resp.Errors, "解析 SQL 失败: "+rerr.Error())
			}
			break
		}
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		resp.Statements++
		clean := stripSQLComments(stmt)
		up := strings.ToUpper(clean)
		// 恢复不执行库级切换语句，避免写到备份来源库
		if strings.HasPrefix(up, "CREATE DATABASE") || strings.HasPrefix(up, "DROP DATABASE") || strings.HasPrefix(up, "USE ") || strings.HasPrefix(up, "SET ") {
			resp.Skipped++
			continue
		}
		tbl := sqlStatementTable(stmt)
		if selected != nil {
			if tbl != "" {
				if !selected[strings.ToLower(tbl)] {
					resp.Skipped++
					continue
				}
			} else if !isSequenceRestoreStmt(up) {
				// 表过滤恢复时仍保留序列创建/复位语句，否则 PG serial 默认值 nextval 会找不到序列
				resp.Skipped++
				continue
			}
		}
		if tbl != "" && !seenTables[strings.ToLower(tbl)] {
			seenTables[strings.ToLower(tbl)] = true
			resp.Tables = append(resp.Tables, tbl)
		}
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
		if !flush() {
			break
		}
		if !execOne(stmt) {
			break
		}
	}
	flush()
	resp.ElapsedMs = time.Since(start).Milliseconds()
	if h.store != nil && resp.Applied > 0 {
		_ = h.store.AppendAudit(&store.AuditRecord{
			Time:   time.Now().Unix(),
			User:   auditUser(r),
			Action: "ddl",
			Detail: truncate(fmt.Sprintf("[备份恢复] %s：语句 %d，成功 %d，跳过 %d，失败 %d", cfg.Name, resp.Statements, resp.Applied, resp.Skipped, resp.Failed), 2000),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}
