package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"omni-console/engine/internal/config"
	"omni-console/engine/internal/idle"
	"omni-console/engine/internal/sqlexec"
	"omni-console/engine/internal/store"
)

// EngineSettingsDTO 引擎存储配置（密码脱敏）。
type EngineSettingsDTO struct {
	Driver   string `json:"driver"`
	Path     string `json:"path"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"` // 返回时固定为 ***
	Database string `json:"database"`
	SSLMode  string `json:"sslMode"`
	DSN      string `json:"dsn"`

	// 运行时信息（只读）
	CurrentDriver   string `json:"currentDriver"`
	CurrentTarget   string `json:"currentTarget"`
	ConfigPath      string `json:"configPath"`
	RestartRequired bool   `json:"restartRequired"`
	// Switched 本次保存是否已在线切换（无需重启）
	Switched bool `json:"switched"`
	// MigrateMode 切换存储时的数据迁移策略：overwrite（覆盖目标库）/ skip（保留目标库已有数据）；
	// 为空时：目标库为空则自动全量迁移，目标库有数据则返回 409 让前端选择。
	MigrateMode string `json:"migrateMode,omitempty"`
	// Migrated 本次切换实际执行的数据迁移结果（未切换/同目标为空）
	Migrated *store.CopyReport `json:"migrated,omitempty"`
}

// SettingsHandler 引擎设置读写。
type SettingsHandler struct {
	configPath string
	curDriver  string
	curTarget  string
	swappable  *store.Swappable
}

// NewSettingsHandler 创建设置处理器。
// swappable 非 nil 时，保存后会在线切换元数据库（无需重启）。
func NewSettingsHandler(
	configPath, curDriver, curTarget string,
	swappable *store.Swappable,
) *SettingsHandler {
	return &SettingsHandler{
		configPath: configPath,
		curDriver:  curDriver,
		curTarget:  curTarget,
		swappable:  swappable,
	}
}

// Register 注册设置相关路由。
func (h *SettingsHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/engine", h.getEngine)
	mux.HandleFunc("POST /api/settings/engine/test", h.testEngine)
	mux.HandleFunc("PUT /api/settings/engine", h.putEngine)
	mux.HandleFunc("GET /api/settings/runtime", h.getRuntime)
	mux.HandleFunc("PUT /api/settings/runtime", h.putRuntime)
}

// RuntimeSettingsDTO 运行期策略设置（连接空闲回收、单条 SQL 执行上限）。
type RuntimeSettingsDTO struct {
	// IdleTimeoutMinutes 超过该分钟数未使用的缓存连接会被自动关闭；0 表示不回收
	IdleTimeoutMinutes        int    `json:"idleTimeoutMinutes"`
	DefaultIdleTimeoutMinutes int    `json:"defaultIdleTimeoutMinutes"`
	IdleTimeoutSeconds        int    `json:"idleTimeoutSeconds"`
	// StatementTimeoutSeconds 单条 SQL 最长执行秒数；0 表示不限
	StatementTimeoutSeconds        int `json:"statementTimeoutSeconds"`
	DefaultStatementTimeoutSeconds int `json:"defaultStatementTimeoutSeconds"`
	// CachedConnections 当前登记在回收表里的连接数（诊断用）
	CachedConnections int    `json:"cachedConnections"`
	ConfigPath        string `json:"configPath"`
}

// defaultStatementTimeout 与 config.Default() 的默认值保持一致，仅用于给前端展示「默认值」。
const defaultStatementTimeout = 300 * time.Second

// getRuntime 返回当前生效的运行期策略。
func (h *SettingsHandler) getRuntime(w http.ResponseWriter, r *http.Request) {
	minutes := int(idle.Default.Timeout() / time.Minute)
	writeJSON(w, http.StatusOK, RuntimeSettingsDTO{
		IdleTimeoutMinutes:             minutes,
		DefaultIdleTimeoutMinutes:      int(idle.DefaultIdleTimeout / time.Minute),
		IdleTimeoutSeconds:             int(idle.Default.Timeout() / time.Second),
		StatementTimeoutSeconds:        int(sqlexec.StatementTimeout() / time.Second),
		DefaultStatementTimeoutSeconds: int(defaultStatementTimeout / time.Second),
		CachedConnections:              idle.Default.Len(),
		ConfigPath:                     h.configPath,
	})
}

// putRuntime 保存运行期策略：写 config.toml 并立即生效，无需重启。
func (h *SettingsHandler) putRuntime(w http.ResponseWriter, r *http.Request) {
	var in RuntimeSettingsDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.IdleTimeoutMinutes < 0 || in.IdleTimeoutMinutes > 7*24*60 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("空闲超时需在 0–10080 分钟之间（0 表示不回收）"))
		return
	}
	if in.StatementTimeoutSeconds < 0 || in.StatementTimeoutSeconds > 7*24*3600 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("SQL 执行上限需在 0–604800 秒之间（0 表示不限）"))
		return
	}
	cur, err := config.Load(h.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	next := *cur
	next.Runtime.IdleTimeoutMinutes = in.IdleTimeoutMinutes
	next.Runtime.StatementTimeoutSeconds = in.StatementTimeoutSeconds
	if err := config.Save(h.configPath, &next); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	idle.Default.SetTimeout(time.Duration(in.IdleTimeoutMinutes) * time.Minute)
	sqlexec.SetStatementTimeout(time.Duration(in.StatementTimeoutSeconds) * time.Second)
	writeJSON(w, http.StatusOK, RuntimeSettingsDTO{
		IdleTimeoutMinutes:             in.IdleTimeoutMinutes,
		DefaultIdleTimeoutMinutes:      int(idle.DefaultIdleTimeout / time.Minute),
		IdleTimeoutSeconds:             in.IdleTimeoutMinutes * 60,
		StatementTimeoutSeconds:        in.StatementTimeoutSeconds,
		DefaultStatementTimeoutSeconds: int(defaultStatementTimeout / time.Second),
		CachedConnections:              idle.Default.Len(),
		ConfigPath:                     h.configPath,
	})
}

func (h *SettingsHandler) toDTO(cfg *config.Config) EngineSettingsDTO {
	return EngineSettingsDTO{
		Driver:   cfg.Store.Driver,
		Path:     cfg.Store.Path,
		Host:     cfg.Store.Host,
		Port:     cfg.Store.Port,
		User:     cfg.Store.User,
		Password: "***",
		Database: cfg.Store.Database,
		SSLMode:  cfg.Store.SSLMode,
		DSN:      cfg.Store.DSN,

		CurrentDriver: h.curDriver,
		// 连接串含主机/账号/口令，不通过接口暴露；currentTarget 保留字段以兼容前端
		CurrentTarget: "",
		ConfigPath:    h.configPath,
	}
}

func (h *SettingsHandler) getEngine(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load(h.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, h.toDTO(cfg))
}

func (h *SettingsHandler) testEngine(w http.ResponseWriter, r *http.Request) {
	var in EngineSettingsDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sc := toStoreConfig(in, "")
	desc, err := store.Probe(sc.Driver, sc.ConnectionString())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": desc})
}

func (h *SettingsHandler) putEngine(w http.ResponseWriter, r *http.Request) {
	var in EngineSettingsDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	old, err := config.Load(h.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// 密码未改（仍为 ***）时沿用旧密码
	sc := toStoreConfig(in, old.Store.Password)
	if normalizeDriver(sc.Driver) == "sqlite" && sc.Path == "" {
		sc.Path = config.DefaultDBPath()
	}

	// 保存前先验证连通性
	if _, err := store.Probe(sc.Driver, sc.ConnectionString()); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	next := *old
	next.Store = sc

	// 目标与当前完全一致（只改了密码以外的字段但最终连接串相同）时不做切换，
	// 否则会把同一个库当成「新库」再迁移一遍自己。
	sameTarget := normalizeDriver(sc.Driver) == normalizeDriver(old.Store.Driver) &&
		strings.TrimSpace(sc.ConnectionString()) == strings.TrimSpace(old.Store.ConnectionString())

	switched := false
	var report *store.CopyReport
	if h.swappable != nil && !sameTarget {
		fresh, err := store.Open(sc.Driver, sc.ConnectionString())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("新存储打开失败: %w", err))
			return
		}
		// 迁移失败或提前返回时关掉新实例，保证旧存储不受影响
		keepFresh := false
		defer func() {
			if !keepFresh {
				_ = fresh.Close()
			}
		}()

		// 只有 SQLite / PostgreSQL / MySQL 三种 SQLStore 能搬数据；
		// 其它实现退化为「只切换、不迁移」。
		if src, ok := h.swappable.Current().(*store.SQLStore); ok {
			if dst, ok := fresh.(*store.SQLStore); ok {
				stats, err := store.InspectBusinessTables(r.Context(), dst)
				if err != nil {
					writeErr(w, http.StatusInternalServerError, fmt.Errorf("检查新存储失败: %w", err))
					return
				}
				mode := strings.TrimSpace(in.MigrateMode)
				if store.HasBusinessData(stats) && mode == "" {
					// 新库里有数据：交给用户决定覆盖还是保留，绝不默认清库
					writeJSON(w, http.StatusConflict, map[string]any{
						"code":    "STORE_NOT_EMPTY",
						"message": "新存储里已经有数据，需要选择如何处理",
						"tables":  stats,
					})
					return
				}
				if mode == "" {
					mode = store.CopyModeOverwrite
				}
				if mode != store.CopyModeOverwrite && mode != store.CopyModeSkip {
					writeErr(w, http.StatusBadRequest, fmt.Errorf("migrateMode 只能是 overwrite 或 skip"))
					return
				}
				if mode == store.CopyModeOverwrite && normalizeDriver(sc.Driver) == "sqlite" {
					// 覆盖会清掉目标库里已有数据，先留一份快照
					if bak, err := store.BackupSQLiteFile(sc.Path); err != nil {
						log.Printf("[settings] 覆盖前备份目标库失败（继续切换）: %v", err)
					} else {
						log.Printf("[settings] 已备份目标 SQLite 到 %s", bak)
					}
				}
				report, err = store.CopyBusinessData(r.Context(), dst, src, mode)
				if err != nil {
					writeErr(w, http.StatusInternalServerError,
						fmt.Errorf("数据迁移失败，已放弃切换（原存储与配置未改动）: %w", err))
					return
				}
			}
		}

		// 迁移成功后才落盘：任何一步失败都不能把配置改成指向半成品
		backupConfig(h.configPath)
		if err := config.Save(h.configPath, &next); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		oldStore := h.swappable.Swap(fresh)
		keepFresh = true
		switched = true
		// 延迟关闭旧实例，避免正在进行中的查询被中断
		if oldStore != nil {
			go func() {
				time.Sleep(3 * time.Second)
				_ = oldStore.Close()
			}()
		}
		h.curDriver = sc.Driver
		h.curTarget = sc.ConnectionString()
	} else {
		backupConfig(h.configPath)
		if err := config.Save(h.configPath, &next); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}

	dto := h.toDTO(&next)
	dto.Switched = switched
	dto.Migrated = report
	// 没有热切换能力时，新配置要等下次启动才生效
	dto.RestartRequired = h.swappable == nil && !sameTarget
	writeJSON(w, http.StatusOK, dto)
}

// backupConfig 保存前备份旧配置（失败不阻塞，仅记日志）。
func backupConfig(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	bak := path + ".bak-" + time.Now().Format("20060102-150405")
	_ = os.MkdirAll(filepath.Dir(bak), 0o755)
	_ = os.WriteFile(bak, data, 0o644)
}

// normalizeDriver 把别名收敛成内部驱动名，便于判断目标是否真的变了。
func normalizeDriver(driver string) string {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "", "sqlite":
		return store.DriverSQLite
	case "postgres", "postgresql":
		return store.DriverPostgres
	case "mysql", "mariadb":
		return store.DriverMySQL
	default:
		return strings.ToLower(strings.TrimSpace(driver))
	}
}

func toStoreConfig(in EngineSettingsDTO, fallbackPassword string) config.StoreConfig {
	pw := in.Password
	if pw == "***" || pw == "" {
		pw = fallbackPassword
	}
	return config.StoreConfig{
		Driver:   strings.TrimSpace(in.Driver),
		Path:     strings.TrimSpace(in.Path),
		Host:     strings.TrimSpace(in.Host),
		Port:     in.Port,
		User:     strings.TrimSpace(in.User),
		Password: pw,
		Database: strings.TrimSpace(in.Database),
		SSLMode:  strings.TrimSpace(in.SSLMode),
		DSN:      strings.TrimSpace(in.DSN),
	}
}
