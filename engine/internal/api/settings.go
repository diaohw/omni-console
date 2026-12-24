package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"omni-console/engine/internal/config"
	"omni-console/engine/internal/idle"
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

// RuntimeSettingsDTO 运行期策略设置（连接空闲回收）。
type RuntimeSettingsDTO struct {
	// IdleTimeoutMinutes 超过该分钟数未使用的缓存连接会被自动关闭；0 表示不回收
	IdleTimeoutMinutes        int    `json:"idleTimeoutMinutes"`
	DefaultIdleTimeoutMinutes int    `json:"defaultIdleTimeoutMinutes"`
	IdleTimeoutSeconds        int    `json:"idleTimeoutSeconds"`
	// CachedConnections 当前登记在回收表里的连接数（诊断用）
	CachedConnections int    `json:"cachedConnections"`
	ConfigPath        string `json:"configPath"`
}

// getRuntime 返回当前生效的空闲回收配置。
func (h *SettingsHandler) getRuntime(w http.ResponseWriter, r *http.Request) {
	minutes := int(idle.Default.Timeout() / time.Minute)
	writeJSON(w, http.StatusOK, RuntimeSettingsDTO{
		IdleTimeoutMinutes:        minutes,
		DefaultIdleTimeoutMinutes: int(idle.DefaultIdleTimeout / time.Minute),
		IdleTimeoutSeconds:        int(idle.Default.Timeout() / time.Second),
		CachedConnections:         idle.Default.Len(),
		ConfigPath:                h.configPath,
	})
}

// putRuntime 保存空闲回收阈值：写 config.toml 并立即生效，无需重启。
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
	cur, err := config.Load(h.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	next := *cur
	next.Runtime.IdleTimeoutMinutes = in.IdleTimeoutMinutes
	if err := config.Save(h.configPath, &next); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	idle.Default.SetTimeout(time.Duration(in.IdleTimeoutMinutes) * time.Minute)
	writeJSON(w, http.StatusOK, RuntimeSettingsDTO{
		IdleTimeoutMinutes:        in.IdleTimeoutMinutes,
		DefaultIdleTimeoutMinutes: int(idle.DefaultIdleTimeout / time.Minute),
		IdleTimeoutSeconds:        in.IdleTimeoutMinutes * 60,
		CachedConnections:         idle.Default.Len(),
		ConfigPath:                h.configPath,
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
	if sc.Driver == "sqlite" && sc.Path == "" {
		sc.Path = config.DefaultDBPath()
	}

	// 保存前先验证连通性
	if _, err := store.Probe(sc.Driver, sc.ConnectionString()); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	next := *old
	next.Store = sc

	// 备份旧配置
	if data, err := os.ReadFile(h.configPath); err == nil {
		bak := h.configPath + ".bak-" + time.Now().Format("20060102-150405")
		_ = os.MkdirAll(filepath.Dir(bak), 0o755)
		_ = os.WriteFile(bak, data, 0o644)
	}

	if err := config.Save(h.configPath, &next); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// 热切换：打开新存储并原子替换（失败则保持原存储不变）
	switched := false
	if h.swappable != nil {
		fresh, err := store.Open(sc.Driver, sc.ConnectionString())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("新存储打开失败: %w", err))
			return
		}
		old := h.swappable.Swap(fresh)
		switched = true
		// 延迟关闭旧实例，避免正在进行中的查询被中断
		if old != nil {
			go func() {
				time.Sleep(3 * time.Second)
				_ = old.Close()
			}()
		}
		// 更新运行时快照
		h.curDriver = sc.Driver
		h.curTarget = sc.ConnectionString()
	}

	dto := h.toDTO(&next)
	dto.RestartRequired = false
	dto.Switched = switched
	writeJSON(w, http.StatusOK, dto)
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
